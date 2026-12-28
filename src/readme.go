package main

import (
	"archive/tar"
	"context"
	"io"
	"net/http"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Authors explain their mods in a readme inside the package. The catalogue does not send it, so the package
// is downloaded when somebody asks and the text is kept beside the pictures.

const (
	readmeEnd = "-r.txt"
	readmeMax = 200 << 10
)

var (
	readmeName = regexp.MustCompile(`(?i)^read[ _-]?me([ _.-].*)?\.(txt|md)$|^read[ _-]?me$`)
	readmeLock sync.Mutex // one download at a time
)

// readReadme finds the readme in a package: the English one, and the one nearest to the top.
func readReadme(from string) (string, error) {
	f, err := os.Open(from)
	if err != nil {
		return "", err
	}
	defer f.Close()
	best, text := 1<<30, ""
	for t := tar.NewReader(f); ; {
		h, err := t.Next()
		if err == io.EOF {
			return text, nil
		}
		if err != nil {
			return text, nil // not a package, for example a single file
		}
		name := path.Base(h.Name)
		if h.Typeflag != tar.TypeReg || !readmeName.MatchString(name) {
			continue
		}
		if rank := strings.Count(path.Clean(h.Name), "/")*1000 + len(name); rank < best {
			b, err := io.ReadAll(io.LimitReader(t, readmeMax))
			if err != nil {
				return text, nil
			}
			best, text = rank, plainText(b)
		}
	}
}

// plainText reads old encodings too and drops what a page cannot show.
func plainText(b []byte) string {
	s := strings.TrimPrefix(string(b), "\ufeff")
	for i := 0; i < 3 && !utf8.ValidString(s) && len(s) > 0; i++ { // a letter cut at the end
		if r, n := utf8.DecodeLastRuneInString(s); r == utf8.RuneError && n == 1 {
			s = s[:len(s)-1]
		}
	}
	if !utf8.ValidString(s) {
		out := make([]rune, len(b))
		for i, c := range b {
			out[i] = rune(c)
		}
		s = string(out)
	}
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < ' ' && r != '\n' && r != '\t' || r >= 0x7f && r < 0xa0 {
			return -1
		}
		return r
	}, s))
}

func (s *server) getReadme(w http.ResponseWriter, r *http.Request, _ *Admin) {
	key := r.URL.Query().Get("key")
	if !modKeyForm.MatchString(key) {
		fail(w, http.StatusBadRequest, "bad_request")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	text, known, err := s.readme(ctx, key, r.URL.Query().Get("fetch") == "1")
	if err != nil {
		oops(w, err)
		return
	}
	reply(w, map[string]any{"text": text, "known": known})
}

// readme returns the text of a package. A package that is not here is downloaded only when somebody asks.
func (s *server) readme(ctx context.Context, key string, fetch bool) (string, bool, error) {
	kept := picturePath(key, readmeEnd)
	if b, err := os.ReadFile(kept); err == nil {
		return string(b), true, nil
	}
	from := ""
	if f, _, err := s.addons.file(ctx, key); err == nil {
		from = f.Path
	} else if files, err := s.mods.scan(ctx); err == nil {
		if i := slices.IndexFunc(files, func(f *modFile) bool { return f.key() == key }); i >= 0 {
			from = files[i].Path
		}
	}
	if from != "" {
		text, err := readReadme(from)
		return text, true, err
	}
	if !fetch {
		return "", false, nil
	}
	readmeLock.Lock()
	defer readmeLock.Unlock()
	if b, err := os.ReadFile(kept); err == nil {
		return string(b), true, nil
	}
	item := s.addons.item(key)
	if item == nil {
		s.mods.mu.Lock()
		if i := slices.IndexFunc(s.mods.catalogue, func(c *catalogueItem) bool { return c.key() == key }); i >= 0 {
			item = s.mods.catalogue[i]
		}
		s.mods.mu.Unlock()
	}
	if item == nil {
		return "", false, codeError("mod_gone")
	}
	if err := roomFor(item.Size); err != nil {
		return "", false, err
	}
	if err := os.MkdirAll(modPictures, 0700); err != nil {
		return "", false, err
	}
	dir, err := os.MkdirTemp(modPictures, "tmp-")
	if err != nil {
		return "", false, err
	}
	defer os.RemoveAll(dir)
	if from, err = fetchContent(ctx, item, dir); err != nil {
		return "", false, err
	}
	text, err := readReadme(from)
	if err == nil {
		err = os.WriteFile(kept, []byte(text), 0600)
	}
	return text, true, err
}

// keepReadme saves the readme of a package that was downloaded for its picture.
func keepReadme(key, from string) {
	if text, err := readReadme(from); err == nil {
		os.WriteFile(picturePath(key, readmeEnd), []byte(text), 0600)
	}
}
