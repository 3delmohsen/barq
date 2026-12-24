package engine

import (
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"strings"
)

// ParseHash accepts "sha256:<hex>" or plain hex and works out the algorithm
// from its length.
func ParseHash(s string) (algo, sum string, err error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if a, b, ok := strings.Cut(s, ":"); ok {
		algo, s = strings.ReplaceAll(strings.TrimSpace(a), "-", ""), strings.TrimSpace(b)
	}
	if _, e := hex.DecodeString(s); e != nil {
		return "", "", fmt.Errorf("not a checksum")
	}
	byLen := map[int]string{32: "md5", 40: "sha1", 64: "sha256", 128: "sha512"}[len(s)]
	if byLen == "" || (algo != "" && algo != byLen) {
		return "", "", fmt.Errorf("unknown checksum type")
	}
	return byLen, s, nil
}

func newHash(algo string) hash.Hash {
	switch algo {
	case "md5":
		return md5.New()
	case "sha1":
		return sha1.New()
	case "sha512":
		return sha512.New()
	}
	return sha256.New()
}

// HashReader computes a checksum, stopping early if ctx is cancelled.
func HashReader(ctx context.Context, r io.Reader, algo string) (string, error) {
	h := newHash(algo)
	buf := make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := r.Read(buf)
		h.Write(buf[:n])
		if err == io.EOF {
			return hex.EncodeToString(h.Sum(nil)), nil
		}
		if err != nil {
			return "", err
		}
	}
}

func VerifyHash(ctx context.Context, f io.ReadSeeker, want string) error {
	algo, sum, err := ParseHash(want)
	if err != nil {
		return fatal(CodeHash, err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return fatal(CodeFile, err)
	}
	got, err := HashReader(ctx, f, algo)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fatal(CodeFile, err)
	}
	if got != sum {
		return fatal(CodeHash, fmt.Errorf("%s is %s", algo, got))
	}
	return nil
}
