package filebridge

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"atelier/internal/winfs"
	"github.com/klauspost/compress/zstd"
)

const ChunkSize = 2 << 20
const SmallChunkSize = 512 << 10
const MaxFile = 200 << 20
const MaxTotal = 512 << 20
const MaxFiles = 512

type Ref struct {
	Hash string `json:"sha256"`
	Size int    `json:"size"`
}
type File struct {
	Path   string `json:"path"`
	Hash   string `json:"sha256"`
	Size   int64  `json:"size"`
	Chunks []Ref  `json:"chunks,omitempty"`
}
type Chunk struct {
	Ref
	Compressed bool   `json:"compressed"`
	Data       []byte `json:"data"`
}
type Manifest []File

func validHash(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == sha256.Size && strings.ToLower(s) == s
}

func (m Manifest) Validate() error {
	if len(m) > MaxFiles {
		return errors.New("manifest file limit exceeded")
	}
	names := map[string]bool{}
	var total int64
	for _, f := range m {
		if f.Path == "." || winfs.Relative(f.Path) != nil || IgnoreDefault(f.Path) || !validHash(f.Hash) || f.Size < 0 || f.Size > MaxFile {
			return errors.New("invalid manifest file")
		}
		name := strings.ToLower(f.Path)
		if names[name] {
			return errors.New("duplicate or case-colliding file")
		}
		names[name] = true
		total += f.Size
		if total > MaxTotal {
			return errors.New("manifest size limit exceeded")
		}
		if len(f.Chunks) > MaxFile/SmallChunkSize+1 {
			return errors.New("too many chunks")
		}
		var sum int64
		for i, c := range f.Chunks {
			if !validHash(c.Hash) || c.Size < 1 || c.Size > ChunkSize || (i+1 < len(f.Chunks) && c.Size != ChunkSize && c.Size != SmallChunkSize) {
				return errors.New("invalid chunk")
			}
			sum += int64(c.Size)
		}
		if sum != f.Size {
			return errors.New("chunk sizes do not match file size")
		}
	}
	for name := range names {
		for dir := filepath.ToSlash(filepath.Dir(name)); dir != "."; dir = filepath.ToSlash(filepath.Dir(dir)) {
			if names[dir] {
				return errors.New("file and directory paths overlap")
			}
		}
	}
	return nil
}

type CAS struct{ dir string }

func NewCAS(dir string) (*CAS, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return &CAS{dir: dir}, nil
}

func hash(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func (c *CAS) Has(ref Ref) bool {
	if !validHash(ref.Hash) {
		return false
	}
	info, err := os.Lstat(filepath.Join(c.dir, ref.Hash))
	return err == nil && info.Mode().IsRegular() && info.Size() == int64(ref.Size)
}

func (c *CAS) Put(ref Ref, r io.Reader) error {
	if !validHash(ref.Hash) || ref.Size < 1 || ref.Size > ChunkSize {
		return errors.New("invalid block descriptor")
	}
	file, err := os.CreateTemp(c.dir, ".chunk-*.atelier.part")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(file, h), io.LimitReader(r, int64(ref.Size)+1))
	if err != nil {
		return err
	}
	if n != int64(ref.Size) || hex.EncodeToString(h.Sum(nil)) != ref.Hash {
		return errors.New("chunk SHA-256 mismatch")
	}
	if c.Has(ref) {
		return nil
	}
	if err = file.Sync(); err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	err = os.Link(file.Name(), filepath.Join(c.dir, ref.Hash))
	if errors.Is(err, os.ErrExist) && c.Has(ref) {
		return nil
	}
	return err
}

func (c *CAS) Receive(chunk Chunk) error {
	if len(chunk.Data) > ChunkSize {
		return errors.New("oversize wire block")
	}
	input := bytes.NewReader(chunk.Data)
	if !chunk.Compressed {
		return c.Put(chunk.Ref, input)
	}
	d, err := zstd.NewReader(input, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(8<<20))
	if err != nil {
		return err
	}
	defer d.Close()
	return c.Put(chunk.Ref, d)
}

func (c *CAS) Send(ref Ref) (Chunk, error) {
	ch := Chunk{Ref: ref}
	if !c.Has(ref) {
		return ch, errors.New("missing block")
	}
	file, err := os.Open(filepath.Join(c.dir, ref.Hash))
	if err != nil {
		return ch, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, int64(ref.Size)+1))
	if err != nil {
		return ch, err
	}
	if len(raw) != ref.Size || hash(raw) != ref.Hash {
		return ch, errors.New("cached block SHA-256 mismatch")
	}
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1), zstd.WithWindowSize(ChunkSize))
	if err != nil {
		return ch, err
	}
	compressed := enc.EncodeAll(raw, nil)
	enc.Close()
	ch.Data = raw
	if len(compressed) < len(raw) {
		ch.Data = compressed
		ch.Compressed = true
	}
	return ch, nil
}

func (c *CAS) Capture(name string, r io.Reader, chunkSize int, limit int64) (File, error) {
	f := File{Path: name}
	if chunkSize != ChunkSize && chunkSize != SmallChunkSize {
		return f, errors.New("invalid chunk size")
	}
	buf := make([]byte, chunkSize)
	whole := sha256.New()
	for {
		n, err := io.ReadFull(r, buf)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return f, err
		}
		if n == 0 {
			break
		}
		f.Size += int64(n)
		if f.Size > limit || f.Size > MaxFile {
			return f, errors.New("file exceeds transfer limit")
		}
		b := buf[:n]
		whole.Write(b)
		ref := Ref{Hash: hash(b), Size: n}
		if !c.Has(ref) {
			if err := c.Put(ref, bytes.NewReader(b)); err != nil {
				return f, err
			}
		}
		f.Chunks = append(f.Chunks, ref)
		if err == io.ErrUnexpectedEOF {
			break
		}
	}
	f.Hash = hex.EncodeToString(whole.Sum(nil))
	return f, nil
}

func (c *CAS) Bitmap(m Manifest) []byte {
	var seq int
	var result []byte
	for _, f := range m {
		for _, ref := range f.Chunks {
			if seq%8 == 0 {
				result = append(result, 0)
			}
			if c.Has(ref) {
				result[seq/8] |= 1 << uint(seq%8)
			}
			seq++
		}
	}
	return result
}

func (c *CAS) Assemble(w io.Writer, f File) error {
	whole := sha256.New()
	var n int64
	for _, ref := range f.Chunks {
		if !c.Has(ref) {
			return errors.New("incomplete transfer")
		}
		part, err := os.Open(filepath.Join(c.dir, ref.Hash))
		if err != nil {
			return err
		}
		block := sha256.New()
		count, err := io.Copy(io.MultiWriter(w, whole, block), io.LimitReader(part, int64(ref.Size)+1))
		part.Close()
		if err != nil {
			return err
		}
		if count != int64(ref.Size) || hex.EncodeToString(block.Sum(nil)) != ref.Hash {
			return errors.New("stored block SHA-256 mismatch")
		}
		n += count
	}
	if n != f.Size || hex.EncodeToString(whole.Sum(nil)) != f.Hash {
		return errors.New("whole file SHA-256 mismatch")
	}
	return nil
}
