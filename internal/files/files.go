package files

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
	"time"
)

const ChunkSize = 2 << 20
const MaxFile = 200 << 20
const maxTaskInput = 512 << 20
const maxInputEntries = 256

var filenames = regexp.MustCompile(`^[^<>:"/\\|?*\x00-\x1f]{1,180}$`)
var uploadID = regexp.MustCompile(`^[a-f0-9]{32}$`)

type Entry struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

func ValidName(name string) bool {
	if !filenames.MatchString(name) || strings.HasPrefix(name, ".") || strings.TrimSpace(name) != name || strings.HasSuffix(name, ".") || strings.HasSuffix(name, ".atelier.part") {
		return false
	}
	device := strings.ToUpper(strings.SplitN(name, ".", 2)[0])
	switch device {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return false
	}
	for _, prefix := range []string{"COM", "LPT"} {
		if strings.HasPrefix(device, prefix) && strings.Contains("123456789¹²³", strings.TrimPrefix(device, prefix)) && len([]rune(device)) == 4 {
			return false
		}
	}
	return true
}

func Upload(root *os.Root, id, name, expected string, offset, total int64, body io.Reader) (bool, string, error) {
	if !ValidName(name) || !uploadID.MatchString(id) || total < 0 || total > MaxFile || offset < 0 || offset > total || offset%ChunkSize != 0 {
		return false, "", errors.New("invalid upload request")
	}
	hash, err := hex.DecodeString(expected)
	if err != nil || len(hash) != sha256.Size {
		return false, "", errors.New("expected SHA-256 for chunk")
	}
	if err := root.Mkdir("staging", 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return false, "", err
	}
	temp := "staging/" + id + "-" + name + ".atelier.part"
	destination := "input/" + name
	if _, err := root.Lstat(destination); !errors.Is(err, fs.ErrNotExist) {
		return false, "", errors.New("file already exists")
	}
	chunkSize := min(total-offset, int64(ChunkSize))
	if err := checkBudget(root, chunkSize, offset == 0); err != nil {
		return false, "", err
	}
	flag := os.O_RDWR
	if offset == 0 {
		flag |= os.O_CREATE | os.O_EXCL
	}
	f, err := root.OpenFile(temp, flag, 0600)
	if err != nil {
		return false, "", err
	}
	defer f.Close()
	keep := offset > 0
	defer func() {
		if !keep {
			_ = root.Remove(temp)
		}
	}()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != offset {
		return false, "", errors.New("unexpected upload offset")
	}
	if _, err = f.Seek(offset, io.SeekStart); err != nil {
		return false, "", err
	}
	digest := sha256.New()
	count, err := io.CopyBuffer(io.MultiWriter(f, digest), io.LimitReader(body, chunkSize+1), make([]byte, 64<<10))
	if err != nil || count != chunkSize || hex.EncodeToString(digest.Sum(nil)) != strings.ToLower(expected) {
		if truncateErr := f.Truncate(offset); truncateErr != nil {
			keep = false
		}
		return false, "", errors.New("chunk size or digest mismatch")
	}
	if offset+count < total {
		keep = true
		return false, "", nil
	}
	if err = f.Sync(); err != nil {
		return false, "", err
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return false, "", err
	}
	whole, err := Digest(f)
	if err != nil {
		return false, "", err
	}
	if err = f.Close(); err != nil {
		return false, "", err
	}
	if err = root.Rename(temp, destination); err != nil {
		return false, "", err
	}
	return true, whole, nil
}

func checkBudget(root *os.Root, additional int64, newFile bool) error {
	total := additional
	entries := 0
	for _, area := range []string{"input", "staging"} {
		f, err := root.Open(area)
		if err != nil {
			return err
		}
		defer f.Close()
		for {
			batch, err := f.ReadDir(32)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return err
			}
			for _, entry := range batch {
				if !entry.Type().IsRegular() {
					continue
				}
				info, err := entry.Info()
				if err != nil {
					return err
				}
				if area == "staging" && strings.HasSuffix(entry.Name(), ".atelier.part") && time.Since(info.ModTime()) > 24*time.Hour {
					if err := root.Remove(area + "/" + entry.Name()); err == nil {
						continue
					}
				}
				entries++
				total += info.Size()
				if total > maxTaskInput || entries > maxInputEntries || (newFile && entries == maxInputEntries) {
					return errors.New("task input quota exceeded")
				}
			}
		}
	}
	return nil
}

func Digest(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.CopyBuffer(h, r, make([]byte, 64<<10)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func Open(root *os.Root, rel string) (*os.File, fs.FileInfo, error) {
	if !fs.ValidPath(rel) || rel == "." || strings.ContainsAny(rel, "\\:") {
		return nil, nil, errors.New("invalid path")
	}
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		if !ValidName(part) {
			return nil, nil, errors.New("invalid filename")
		}
		info, err := root.Lstat(strings.Join(parts[:i+1], "/"))
		if err != nil || info.Mode()&fs.ModeSymlink != 0 {
			return nil, nil, errors.New("invalid file")
		}
	}
	info, err := root.Stat(rel)
	if err != nil || !info.Mode().IsRegular() {
		return nil, nil, errors.New("file unavailable")
	}
	f, err := root.Open(rel)
	return f, info, err
}

func List(root *os.Root, limit int) ([]Entry, error) {
	result := make([]Entry, 0)
	visited := 0
	var walk func(string, int) error
	walk = func(dir string, depth int) error {
		if depth > 8 || visited >= limit {
			return nil
		}
		f, err := root.Open(dir)
		if err != nil {
			return err
		}
		defer f.Close()
		for visited < limit {
			entries, err := f.ReadDir(min(limit-visited, 64))
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			for _, entry := range entries {
				if visited >= limit {
					return nil
				}
				visited++
				if !ValidName(entry.Name()) || entry.Type()&fs.ModeSymlink != 0 {
					continue
				}
				rel := path.Join(dir, entry.Name())
				if entry.IsDir() {
					if err := walk(rel, depth+1); err != nil {
						return err
					}
				} else if entry.Type().IsRegular() {
					info, err := entry.Info()
					if err != nil {
						return err
					}
					result = append(result, Entry{Path: rel, Size: info.Size()})
				}
			}
		}
		return nil
	}
	err := walk(".", 0)
	return result, err
}
