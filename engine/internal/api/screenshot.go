package api

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// handleFindingScreenshot serves GET /api/findings/{id}/screenshot.
//
// The stored screenshot_path is treated as untrusted: it is resolved to an
// absolute path and verified (after symlink resolution) to live under the
// configured evidence directory. Anything that escapes — a `../` component, a
// symlink pointing outside, or a missing file — yields 404, never 500.
func (s *Server) handleFindingScreenshot(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		findingNotFound(w)
		return
	}
	f, err := s.store.GetFindingForUser(id, u.ID)
	if err != nil {
		findingNotFound(w)
		return
	}
	if f.ScreenshotPath == "" {
		findingNotFound(w)
		return
	}

	abs, err := resolveEvidencePath(s.cfg.EvidenceDir, f.ScreenshotPath)
	if err != nil {
		s.log.Warn("screenshot resolve failed", "finding", id, "path", f.ScreenshotPath, "err", err)
		findingNotFound(w)
		return
	}

	w.Header().Set("Content-Type", detectImageContentType(abs))
	w.Header().Set("Cache-Control", "private, no-store")
	http.ServeFile(w, r, abs)
}

// resolveEvidencePath resolves a stored screenshot path to an absolute,
// symlink-free path and verifies it is contained within evidenceDir. It
// returns the validated path or an error when the path is missing, unresolvable
// or escapes the evidence directory.
func resolveEvidencePath(evidenceDir, stored string) (string, error) {
	if strings.TrimSpace(stored) == "" {
		return "", errors.New("empty screenshot path")
	}

	absDir, err := filepath.Abs(evidenceDir)
	if err != nil {
		return "", err
	}
	evalDir, err := filepath.EvalSymlinks(absDir)
	if err != nil {
		return "", err
	}

	// The stored path was produced by filepath.Join(evidenceDir, name) at save
	// time, so a relative value is relative to the process working directory.
	target := stored
	if !filepath.IsAbs(target) {
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		target = filepath.Join(cwd, target)
	}
	target = filepath.Clean(target)

	evalTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", err
	}

	rel, err := filepath.Rel(evalDir, evalTarget)
	if err != nil {
		return "", err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("screenshot path escapes evidence directory")
	}
	return evalTarget, nil
}

// detectImageContentType sniffs the first bytes of the file and returns a
// Content-Type. Unrecognised content defaults to image/png (screenshots are
// PNGs from Cloudflare URL Scanner).
func detectImageContentType(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return "image/png"
	}
	defer f.Close()

	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	if n == 0 {
		return "image/png"
	}
	if ct := http.DetectContentType(head[:n]); ct != "application/octet-stream" {
		return ct
	}
	return "image/png"
}
