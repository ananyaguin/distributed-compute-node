// Package blob stores files by their SHA-256, on the hub and in each node's cache.
package blob

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

var validSHA = regexp.MustCompile(`^[0-9a-f]{64}$`)

func ValidSHA(s string) bool { return validSHA.MatchString(s) }

type Store struct{ Dir string }

func (s Store) Path(sha string) string { return filepath.Join(s.Dir, sha[:2], sha) }

func (s Store) Has(sha string) bool {
	if !ValidSHA(sha) {
		return false
	}
	_, err := os.Stat(s.Path(sha))
	return err == nil
}

var ErrMismatch = errors.New("file content does not match its checksum")

// Put stores r if its SHA-256 is want, reading at most max bytes.
func (s Store) Put(r io.Reader, want string, max int64) (int64, error) {
	if !ValidSHA(want) {
		return 0, errors.New("invalid checksum")
	}
	if s.Has(want) {
		n, err := io.Copy(io.Discard, io.LimitReader(r, max))
		return n, err
	}
	dst := s.Path(want)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".up-*")
	if err != nil {
		return 0, err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(r, max+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return n, err
	}
	if n > max {
		return n, fmt.Errorf("file is larger than the %d MB limit", max>>20)
	}
	if hex.EncodeToString(h.Sum(nil)) != want {
		return n, ErrMismatch
	}
	os.Chmod(tmp.Name(), 0o444) // tasks get hard links to stored files: keep them from editing the shared copy
	return n, os.Rename(tmp.Name(), dst)
}

// HashFile returns a file's SHA-256 and size.
func HashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), n, err
}

// CopyOut places a stored file at dst (hard link when possible, else a copy).
func (s Store) CopyOut(sha, dst string) error {
	src := s.Path(sha)
	if err := os.Link(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
