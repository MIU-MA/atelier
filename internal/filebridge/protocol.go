package filebridge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"atelier/internal/device"
	"atelier/internal/winfs"
)

const (
	BrowseMethod   = "file.list"
	PushMethod     = "file.push"
	BeginMethod    = "upload.begin"
	SizeMethod     = "upload.chunk_size"
	ChunkMethod    = "upload.chunk"
	CommitMethod   = "upload.commit"
	DeliverMethod  = "delivery.apply"
	FetchMethod    = "delivery.chunk"
	ProgressMethod = "delivery.progress"
)

type Location struct {
	Root   int    `json:"root"`
	Path   string `json:"path"`
	Single bool   `json:"single,omitempty"`
	RootID string `json:"root_id,omitempty"`
}
type Browse struct {
	Roots   int           `json:"roots"`
	Entries []winfs.Entry `json:"entries"`
}
type Pull struct {
	Task     string   `json:"task"`
	Location Location `json:"location"`
}
type Upload struct {
	Pull
	ChunkSize int      `json:"chunk_size"`
	Files     Manifest `json:"files"`
}
type Ticket struct {
	ID     string `json:"id"`
	Bitmap []byte `json:"bitmap"`
	Done   bool   `json:"done"`
}
type UploadChunk struct {
	ID    string `json:"id"`
	Chunk Chunk  `json:"chunk"`
}
type Change struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	Before string `json:"before,omitempty"`
	File   *File  `json:"file,omitempty"`
}
type Delivery struct {
	ID        string   `json:"id"`
	Task      string   `json:"task"`
	Mode      string   `json:"mode"`
	Location  Location `json:"location"`
	Changes   []Change `json:"changes"`
	ChunkSize int      `json:"chunk_size,omitempty"`
}
type Progress struct {
	ID     string
	Bitmap []byte
}

type Fetch struct {
	ID  string `json:"id"`
	Ref Ref    `json:"ref"`
}

func Call(ctx context.Context, peer *device.Peer, method string, in, out any) error {
	t := 30 * time.Second
	if method == PushMethod || method == DeliverMethod {
		t = 20 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, t)
	defer cancel()
	return peer.Call(ctx, method, in, out)
}

func Pending(bitmap []byte, index int) bool {
	return index/8 >= len(bitmap) || bitmap[index/8]&(1<<uint(index%8)) == 0
}

func Compare(base, work Manifest) []Change {
	result := make([]Change, 0)
	old := make(map[string]File, len(base))
	for _, f := range base {
		old[strings.ToLower(f.Path)] = f
	}
	for i := range work {
		f := &work[i]
		before, exists := old[strings.ToLower(f.Path)]
		delete(old, strings.ToLower(f.Path))
		if !exists {
			result = append(result, Change{Path: f.Path, Kind: "added", File: f})
		} else if before.Hash != f.Hash {
			result = append(result, Change{Path: f.Path, Kind: "modified", File: f, Before: before.Hash})
		}
	}
	for _, f := range base {
		if _, ok := old[strings.ToLower(f.Path)]; ok {
			result = append(result, Change{Path: f.Path, Kind: "deleted", Before: f.Hash})
		}
	}
	return result
}

type Agent struct {
	FS           *winfs.FS
	CAS          *CAS
	Deliverables Location
	Limit        int64
	Ignores      []string
}

func (a *Agent) Handler(ctx context.Context, peer *device.Peer, method string, body json.RawMessage) (any, error) {
	switch method {
	case BrowseMethod:
		var location Location
		if err := json.Unmarshal(body, &location); err != nil {
			return nil, err
		}
		if location.Path == "" {
			location.Path = "."
		}
		if location.Root < 0 {
			return Browse{Roots: a.FS.RootCount()}, nil
		}
		entries, err := a.FS.List(location.Root, location.Path)
		return Browse{Roots: a.FS.RootCount(), Entries: entries}, err
	case PushMethod:
		var request Pull
		if err := json.Unmarshal(body, &request); err != nil {
			return nil, err
		}
		return nil, a.Upload(ctx, peer, request)
	case DeliverMethod:
		var delivery Delivery
		if err := json.Unmarshal(body, &delivery); err != nil {
			return nil, err
		}
		err := a.Deliver(ctx, peer, delivery)
		if errors.Is(err, winfs.ErrConflict) || errors.Is(err, winfs.ErrPath) || errors.Is(err, winfs.ErrDigest) {
			// Permanent local failures can be recorded; network interruptions remain pending.
			return map[string]string{"error": err.Error()}, nil
		}
		return map[string]string{}, err
	default:
		return nil, errors.New("unsupported file operation")
	}
}

func (a *Agent) manifest(ctx context.Context, l Location, chunkSize int) (Manifest, error) {
	top, err := a.FS.OpenRead(l.Root, l.Path)
	if err != nil {
		return nil, err
	}
	stat, err := top.Stat()
	top.Close()
	if err != nil {
		return nil, err
	}
	if !stat.IsDir() {
		name := path.Base(l.Path)
		if IgnoreDefault(name) {
			return nil, winfs.ErrPath
		}
		f, err := a.FS.OpenRead(l.Root, l.Path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		item, err := a.CAS.Capture(name, f, chunkSize, a.Limit)
		return Manifest{item}, err
	}
	var manifest Manifest
	var total int64
	var rules Ignore
	rules.Add(".", strings.NewReader(strings.Join(a.Ignores, "\n")))
	var walk func(string, int, Ignore) error
	walk = func(dir string, depth int, rules Ignore) error {
		if depth > 32 {
			return errors.New("directory nesting exceeds transfer limit")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if gitignore, err := a.FS.OpenRead(l.Root, path.Join(l.Path, dir, ".gitignore")); err == nil {
			rules.rules = append([]rule(nil), rules.rules...)
			rules.Add(dir, gitignore)
			gitignore.Close()
		}
		entries, err := a.FS.List(l.Root, path.Join(l.Path, dir))
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name := path.Join(dir, entry.Name)
			if rules.Match(name, entry.Dir) {
				continue
			}
			if entry.Dir {
				if err = walk(name, depth+1, rules); err != nil {
					return err
				}
				continue
			}
			if len(manifest) >= MaxFiles || total+entry.Size > MaxTotal || entry.Size > a.Limit {
				return errors.New("transfer quota exceeded")
			}
			f, err := a.FS.OpenRead(l.Root, path.Join(l.Path, name))
			if err != nil {
				return err
			}
			item, err := a.CAS.Capture(name, f, chunkSize, min(a.Limit, MaxTotal-total))
			f.Close()
			if err != nil {
				return err
			}
			total += item.Size
			manifest = append(manifest, item)
		}
		return nil
	}
	err = walk(".", 0, rules)
	sort.Slice(manifest, func(i, j int) bool { return manifest[i].Path < manifest[j].Path })
	return manifest, err
}

func (a *Agent) Upload(ctx context.Context, peer *device.Peer, req Pull) error {
	selected, err := a.FS.OpenRead(req.Location.Root, req.Location.Path)
	if err != nil {
		return err
	}
	info, err := selected.Stat()
	selected.Close()
	if err != nil {
		return err
	}
	req.Location.Single = !info.IsDir()
	req.Location.RootID = a.FS.RootID(req.Location.Root)
	var size int
	if err := Call(ctx, peer, SizeMethod, req, &size); err != nil {
		return err
	}
	manifest, err := a.manifest(ctx, req.Location, size)
	if err != nil {
		return err
	}
	if err = manifest.Validate(); err != nil {
		return err
	}
	var ticket Ticket
	if err = Call(ctx, peer, BeginMethod, Upload{Pull: req, Files: manifest, ChunkSize: size}, &ticket); err != nil {
		return err
	}
	if ticket.Done {
		return nil
	}
	index := 0
	for _, f := range manifest {
		for _, ref := range f.Chunks {
			if Pending(ticket.Bitmap, index) {
				chunk, err := a.CAS.Send(ref)
				if err != nil {
					return err
				}
				if err = Call(ctx, peer, ChunkMethod, UploadChunk{ID: ticket.ID, Chunk: chunk}, nil); err != nil {
					return err
				}
			}
			index++
		}
	}
	return Call(ctx, peer, CommitMethod, ticket.ID, nil)
}

func (a *Agent) Deliver(ctx context.Context, peer *device.Peer, d Delivery) error {
	if d.Mode != "A" && d.Mode != "B" || len(d.Changes) > 2*MaxFiles || !validID(d.Task) || !validID(d.ID) {
		return winfs.ErrPath
	}
	loc := d.Location
	if d.Mode == "A" {
		loc = a.Deliverables
		if loc.Root < 0 {
			return winfs.ErrPath
		}
		loc.Path = path.Join(loc.Path, d.Task)
	}
	if loc.Single || winfs.Relative(loc.Path) != nil || d.Mode == "B" && (loc.RootID == "" || loc.RootID != a.FS.RootID(loc.Root)) {
		return winfs.ErrPath
	}
	for _, change := range d.Changes {
		if winfs.Relative(change.Path) != nil || change.Path == "." || IgnoreDefault(change.Path) {
			return winfs.ErrPath
		}
		if change.Kind == "deleted" {
			if d.Mode != "B" || !validHash(change.Before) || change.File != nil {
				return winfs.ErrPath
			}
			continue
		}
		if change.File == nil || change.File.Path != change.Path || change.File.Size > a.Limit ||
			(change.Kind != "added" && change.Kind != "modified") || change.Before != "" && !validHash(change.Before) {
			return winfs.ErrPath
		}
	}
	var files Manifest
	for _, change := range d.Changes {
		if change.File != nil {
			files = append(files, *change.File)
		}
	}
	if err := files.Validate(); err != nil {
		return winfs.ErrPath
	}
	mark := func() error {
		return Call(ctx, peer, ProgressMethod, Progress{ID: d.ID, Bitmap: a.CAS.Bitmap(files)}, nil)
	}
	if err := mark(); err != nil {
		return err
	}
	for _, change := range d.Changes {
		if err := ctx.Err(); err != nil {
			return err
		}
		if change.File == nil {
			continue
		}
		f := *change.File
		for _, ref := range f.Chunks {
			if a.CAS.Has(ref) {
				continue
			}
			var block Chunk
			if err := Call(ctx, peer, FetchMethod, Fetch{ID: d.ID, Ref: ref}, &block); err != nil {
				return err
			}
			if block.Ref != ref {
				return winfs.ErrDigest
			}
			if err := a.CAS.Receive(block); err != nil {
				return winfs.ErrDigest
			}
			if err := mark(); err != nil {
				return err
			}
		}
		r, w := io.Pipe()
		go func() { _ = w.CloseWithError(a.CAS.Assemble(w, f)) }()
		baseline := change.Before
		if d.Mode == "A" {
			baseline = ""
		}
		err := a.FS.Put(loc.Root, loc.Path, change.Path, r, f.Size, f.Hash, baseline)
		r.Close()
		if err != nil {
			return err
		}
	}
	for _, change := range d.Changes {
		if change.Kind == "deleted" {
			if err := a.FS.Trash(loc.Root, loc.Path, change.Path, change.Before); err != nil {
				return err
			}
		}
	}
	return nil
}

func validID(id string) bool {
	return len(id) == 32 && strings.Trim(id, "0123456789abcdef") == ""
}

func CaptureRoot(ctx context.Context, c *CAS, dir string) (Manifest, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var m Manifest
	var total int64
	err = filepath.WalkDir(dir, func(filename string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, filename)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if winfs.Relative(rel) != nil || IgnoreDefault(rel) || entry.Type()&os.ModeSymlink != 0 {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		if len(m) >= MaxFiles {
			return errors.New("workspace file limit exceeded")
		}
		f, err := root.Open(rel)
		if err != nil {
			return err
		}
		item, err := c.Capture(rel, f, ChunkSize, MaxTotal-total)
		f.Close()
		if err != nil {
			return err
		}
		total += item.Size
		m = append(m, item)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return m, m.Validate()
}
