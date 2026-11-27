package files

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"testing"
)

func TestChunkVerificationAndAtomicPublish(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err = root.Mkdir("input", 0700); err != nil {
		t.Fatal(err)
	}
	in, err := root.OpenRoot("input")
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	id := "00112233445566778899aabbccddeeff"
	first := bytes.Repeat([]byte{7}, ChunkSize)
	last := []byte("test")
	total := int64(len(first) + len(last))
	checksum := func(s []byte) string { return fmt.Sprintf("%x", sha256.Sum256(s)) }
	done, _, err := Upload(root, id, "测试.md", checksum(first), 0, total, bytes.NewReader(first))
	if done || err != nil {
		t.Fatal(done, err)
	}
	if _, err = in.Stat("测试.md"); !os.IsNotExist(err) {
		t.Fatal("published partial file")
	}
	if _, _, err = Upload(root, id, "测试.md", checksum([]byte("bad!")), ChunkSize, total, bytes.NewReader(last)); err == nil {
		t.Fatal("accepted corrupt chunk")
	}
	done, digest, err := Upload(root, id, "测试.md", checksum(last), ChunkSize, total, bytes.NewReader(last))
	if !done || err != nil || digest != checksum(append(first, last...)) {
		t.Fatal(done, digest, err)
	}
	list, err := List(in, 10)
	if err != nil || len(list) != 1 || list[0].Size != total {
		t.Fatal(list, err)
	}
	for _, path := range []string{"../test", "..", "a:b", "NUL.txt", "test.", "a\\b", "COM².txt"} {
		if ValidName(path) {
			t.Fatal("unsafe filename", path)
		}
	}
}
