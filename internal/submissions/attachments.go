package submissions

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Attachment owns an unlinked snapshot for one submission.
type Attachment struct {
	Name     string
	Filename string
	Size     int64
	File     *os.File
}

func CloseAttachments(files []Attachment) {
	for _, file := range files {
		file.File.Close()
	}
}

type checkedReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r checkedReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

func SnapshotAttachments(ctx context.Context, paths map[string]string) ([]Attachment, error) {
	if len(paths) > 8 {
		return nil, errors.New("at most eight attachments")
	}
	names := make([]string, 0, len(paths))
	for name := range paths {
		names = append(names, name)
	}
	sort.Strings(names)
	files := []Attachment{}
	for _, name := range names {
		file, err := snapshot(ctx, name, paths[name])
		if err != nil {
			CloseAttachments(files)
			return nil, err
		}
		files = append(files, file)
	}
	return files, nil
}
func snapshot(ctx context.Context, name, path string) (Attachment, error) {
	var result Attachment
	invalid := errors.New("invalid or changing attachment")
	if name == "" || name == "payload" || strings.ContainsAny(name, "\r\n\x00") || strings.ContainsAny(filepath.Base(path), "\r\n\x00") {
		return result, invalid
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return result, invalid
	}
	source, err := os.Open(path)
	if err != nil {
		return result, err
	}
	defer source.Close()
	opened, err := source.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return result, invalid
	}
	target, err := snapshotFile()
	if err != nil {
		return result, err
	}
	success := false
	defer func() {
		if !success {
			target.Close()
		}
	}()
	n, err := io.Copy(target, checkedReader{ctx, io.NewSectionReader(source, 0, opened.Size())})
	if err != nil {
		return result, err
	}
	after, err := os.Lstat(path)
	if err != nil || !os.SameFile(opened, after) || n != opened.Size() || after.Size() != opened.Size() || !after.ModTime().Equal(opened.ModTime()) {
		return result, invalid
	}
	result = Attachment{Name: name, Filename: filepath.Base(path), Size: n, File: target}
	success = true
	return result, nil
}
