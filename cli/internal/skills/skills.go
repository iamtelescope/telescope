package skills

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"sort"
)

//go:embed files
var embedded embed.FS

type File struct {
	Path    string
	Content []byte
}

func Files() []File {
	var out []File
	_ = fs.WalkDir(embedded, "files", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := embedded.ReadFile(p)
		if err != nil {
			return err
		}
		out = append(out, File{Path: p[len("files/"):], Content: raw})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func Hash(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
