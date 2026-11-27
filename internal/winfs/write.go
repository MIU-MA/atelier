package winfs

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

var ErrConflict = errors.New("local file differs from the expected version")
var ErrDigest = errors.New("file SHA-256 mismatch")

type Entry struct {
	Name string `json:"name"`
	Dir  bool   `json:"dir"`
	Size int64  `json:"size"`
}

func (f *FS) List(index int, rel string) ([]Entry, error) {
	dir, err := f.OpenRead(index, rel)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	result := make([]Entry, 0)
	for {
		entries, err := dir.ReadDir(128)
		for _, e := range entries {
			if Relative(e.Name()) != nil || e.Type()&os.ModeSymlink != 0 {
				continue
			}
			info, eerr := e.Info()
			if eerr != nil || (!info.IsDir() && !info.Mode().IsRegular()) {
				continue
			}
			if len(result) >= 2000 {
				return nil, errors.New("directory exceeds browse limit")
			}
			result = append(result, Entry{Name: e.Name(), Dir: info.IsDir(), Size: info.Size()})
		}
		if err == io.EOF {
			return result, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

func digest(file *os.File) (string, error) {
	h := sha256.New()
	_, err := io.Copy(h, file)
	return hex.EncodeToString(h.Sum(nil)), err
}

// inspect checks the expected baseline hash. An empty baseline requires a new
// file. Reapplying an already-published digest is safe after a lost receipt.
func inspect(r *os.Root, target, baseline, incoming string) (*os.File, bool, error) {
	info, err := r.Lstat(target)
	if os.IsNotExist(err) {
		if baseline != "" && incoming != "" {
			return nil, false, ErrConflict
		}
		return nil, incoming == "", nil
	}
	if err != nil {
		return nil, false, err
	}
	if !info.Mode().IsRegular() || info.Size() > 200<<20 {
		return nil, false, ErrPath
	}
	old, err := r.Open(target)
	if err != nil {
		return nil, false, err
	}
	sum, err := digest(old)
	if err != nil || sum == incoming || sum != baseline {
		old.Close()
		if err != nil {
			return nil, false, err
		}
		if sum == incoming {
			return nil, true, nil
		}
		return nil, false, ErrConflict
	}
	if _, err = old.Seek(0, io.SeekStart); err != nil {
		old.Close()
		return nil, false, err
	}
	return old, false, nil
}

func (f *FS) archive(index int, project, kind, rel string) (*os.Root, string, error) {
	prefix := filepath.Join(project, kind)
	r, err := f.check(index, filepath.ToSlash(prefix), true)
	if err != nil {
		return nil, "", err
	}
	if err = r.MkdirAll(prefix, 0700); err != nil {
		return nil, "", err
	}
	// Waiters and retries in the same second use a separate timestamp directory.
	for offset := 0; offset < 60; offset++ {
		stamp := time.Now().UTC().Add(time.Duration(offset) * time.Second).Format("20060102-150405")
		dir := filepath.Join(prefix, stamp)
		if _, err := f.check(index, filepath.ToSlash(dir), true); err != nil {
			return nil, "", err
		}
		if err = r.MkdirAll(dir, 0700); err != nil {
			return nil, "", err
		}
		dest := filepath.Join(dir, rel)
		if _, err := f.check(index, filepath.ToSlash(dest), true); err != nil {
			return nil, "", err
		}
		if _, err = r.Lstat(dest); err == nil {
			continue
		} else if !os.IsNotExist(err) {
			return nil, "", err
		}
		if err := r.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			return nil, "", err
		}
		return r, dest, nil
	}
	return nil, "", errors.New("archive timestamp slots exhausted")
}

func writeFile(root *os.Root, path string, source io.Reader, size int64) (string, error) {
	file, err := root.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(source, size+1))
	if err == nil && n != size {
		err = errors.New("file size mismatch")
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = root.Remove(path)
	}
	return hex.EncodeToString(hash.Sum(nil)), err
}

func (f *FS) Put(index int, project, rel string, source io.Reader, size int64, incoming, baseline string) error {
	if Relative(project) != nil || Relative(rel) != nil || rel == "." || size < 0 || size > 200<<20 || len(incoming) != 64 {
		return ErrPath
	}
	target := filepath.Join(project, rel)
	r, err := f.check(index, filepath.ToSlash(target), false)
	if err != nil {
		return err
	}
	old, already, err := inspect(r, target, baseline, incoming)
	if err != nil || already {
		return err
	}
	if old != nil {
		defer old.Close()
	}
	if err = r.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return err
	}
	nonce := make([]byte, 8)
	if _, err = rand.Read(nonce); err != nil {
		return err
	}
	temp := filepath.Join(filepath.Dir(target), ".atelier-"+hex.EncodeToString(nonce)+".atelier.part")
	sum, err := writeFile(r, temp, source, size)
	if err != nil {
		return err
	}
	defer r.Remove(temp)
	if sum != incoming {
		return ErrDigest
	}

	if old == nil {
		// Hard linking the staged file publishes atomically and exclusively.
		return r.Link(temp, target)
	}
	current, err := r.Lstat(target)
	if err != nil {
		return err
	}
	previous, err := old.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(current, previous) {
		return ErrConflict
	}
	backupRoot, dest, err := f.archive(index, project, ".atelier-backup", filepath.FromSlash(rel))
	if err != nil {
		return err
	}
	backupHash, err := writeFile(backupRoot, dest, old, previous.Size())
	if err != nil {
		return err
	}
	if backupHash != baseline {
		return ErrConflict
	}
	if err = old.Close(); err != nil {
		return err
	}
	// NTFS can transiently deny replacement when another reader holds a handle.
	for attempt := 0; ; attempt++ {
		err = r.Rename(temp, target)
		if err == nil || runtime.GOOS != "windows" || attempt == 4 {
			return err
		}
		time.Sleep(40 * time.Millisecond)
	}
}

func (f *FS) Trash(index int, project, rel, baseline string) error {
	if Relative(project) != nil || Relative(rel) != nil || rel == "." || len(baseline) != 64 {
		return ErrPath
	}
	target := filepath.Join(project, rel)
	r, err := f.check(index, filepath.ToSlash(target), false)
	if err != nil {
		return err
	}
	old, already, err := inspect(r, target, baseline, "")
	if err != nil || already {
		return err
	}
	if err = old.Close(); err != nil {
		return err
	}
	_, dest, err := f.archive(index, project, ".atelier-trash", filepath.FromSlash(rel))
	if err != nil {
		return err
	}
	return r.Rename(target, dest)
}

func Join(parts ...string) string {
	return strings.ReplaceAll(filepath.Join(parts...), string(os.PathSeparator), "/")
}
