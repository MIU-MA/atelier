package filebridge

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"path/filepath"
	"testing"

	"atelier/internal/audit"
	"atelier/internal/store"
)

func TestChunksResumeAndRejectTampering(t *testing.T) {
	source, err := NewCAS(filepath.Join(t.TempDir(), "source"))
	if err != nil {
		t.Fatal(err)
	}
	destPath := filepath.Join(t.TempDir(), "destination")
	dest, err := NewCAS(destPath)
	if err != nil {
		t.Fatal(err)
	}
	payload := bytes.Repeat([]byte("hello from Atelier\n"), (2*ChunkSize+123)/19)
	manifest, err := source.Capture("hello.txt", bytes.NewReader(payload), ChunkSize, MaxFile)
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.Chunks) < 2 {
		t.Fatal("fixture must have multiple chunks")
	}
	last := manifest.Chunks[len(manifest.Chunks)-1]
	wire, err := source.Send(last)
	if err != nil {
		t.Fatal(err)
	}
	if err = dest.Receive(wire); err != nil {
		t.Fatal(err)
	}
	dest, err = NewCAS(destPath)
	if err != nil {
		t.Fatal(err)
	}
	bitmap := dest.Bitmap(Manifest{manifest})
	if !Pending(bitmap, 0) || Pending(bitmap, len(manifest.Chunks)-1) {
		t.Fatalf("resume bitmap: %08b", bitmap)
	}
	bad, err := source.Send(manifest.Chunks[0])
	if err != nil {
		t.Fatal(err)
	}
	if !bad.Compressed {
		t.Fatal("expected repetitive content to compress")
	}
	bad.Data[0] ^= 1
	if err = dest.Receive(bad); err == nil {
		t.Fatal("tampered chunk accepted")
	}
	if err = dest.Assemble(io.Discard, manifest); err == nil {
		t.Fatal("incomplete assembly accepted")
	}
	for i, ref := range manifest.Chunks {
		if Pending(bitmap, i) {
			ch, err := source.Send(ref)
			if err != nil {
				t.Fatal(err)
			}
			if err = dest.Receive(ch); err != nil {
				t.Fatal(err)
			}
		}
	}
	var out bytes.Buffer
	if err = dest.Assemble(&out, manifest); err != nil || !bytes.Equal(out.Bytes(), payload) {
		t.Fatalf("resumed digest: %v", err)
	}
	manifest.Hash = hash([]byte("different"))
	if err = dest.Assemble(io.Discard, manifest); err == nil {
		t.Fatal("whole-file tampering accepted")
	}
}

func TestOfflineQueuePersistsAndReceipts(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "state.db")
	db, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	owner := "deadbeefdeadbeefdeadbeefdeadbeef"
	task := "0123456789abcdef0123456789abcdef"
	_, err = db.Exec("INSERT INTO devices(id,name,ed25519_pub_key) VALUES(?,?,?)", owner, "owner", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("INSERT INTO tasks(id,title,goal,harness_id,status) VALUES(?,?,?,'codex','COMPLETED')", task, "deliver", "test")
	if err != nil {
		t.Fatal(err)
	}
	cas, err := NewCAS(filepath.Join(dir, "chunks"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := cas.Capture("report.txt", bytes.NewBufferString("report"), ChunkSize, MaxFile)
	if err != nil {
		t.Fatal(err)
	}
	d := Delivery{ID: task, Task: task, Mode: "A", Changes: Compare(nil, Manifest{f})}
	q := Queue{DB: db, Log: audit.New(db, make([]byte, 32)), CAS: cas}
	if err = q.Enqueue(ctx, owner, "local", d); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	q = Queue{DB: db, Log: audit.New(db, make([]byte, 32)), CAS: cas}
	pending, err := q.Next(ctx, owner)
	if err != nil || pending.ID != d.ID {
		t.Fatalf("pending: %+v %v", pending, err)
	}
	if _, err = q.Fetch(ctx, "unpaired", Fetch{ID: d.ID, Ref: f.Chunks[0]}); err == nil {
		t.Fatal("another device could fetch queued bytes")
	}
	if err = q.reblockDelivery(ctx, owner, &pending); err != nil || pending.ChunkSize != SmallChunkSize {
		t.Fatalf("adaptive delivery: %v", err)
	}
	if _, err = q.Fetch(ctx, owner, Fetch{ID: d.ID, Ref: f.Chunks[0]}); err != nil {
		t.Fatal(err)
	}
	if err = q.Receipt(ctx, owner, pending, ""); err != nil {
		t.Fatal(err)
	}
	if _, err = q.Next(ctx, owner); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("delivery replayed after receipt: %v", err)
	}
	var status string
	if err = db.QueryRow("SELECT status FROM tasks WHERE id=?", task).Scan(&status); err != nil || status != "COMPLETED" {
		t.Fatalf("task: %s %v", status, err)
	}
}

func TestIgnoreRules(t *testing.T) {
	var i Ignore
	i.Add(".", bytes.NewBufferString("*.tmp\n!important.tmp\n/build/*.txt\n**/empty/\n"))
	i.Add("src", bytes.NewBufferString("/ignored.go\n"))
	for _, v := range []struct {
		p           string
		dir, ignore bool
	}{
		{"node_modules", true, true}, {"src/a.tmp", false, true}, {"src/important.tmp", false, false},
		{"build/a.txt", false, true}, {"a/build/a.txt", false, false}, {"a/empty", true, true},
		{"src/ignored.go", false, true}, {"src/extra/ignored.go", false, false}, {".atelier-trash", true, true},
	} {
		if i.Match(v.p, v.dir) != v.ignore {
			t.Errorf("wrong ignore result for %s", v.p)
		}
	}
}
