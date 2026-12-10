package bundle

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	maxMetaSize     = 64 << 20
	maxManifestSize = 4 << 20
)

// ErrCorrupt — архив повреждён или не соответствует своим метаданным.
var ErrCorrupt = errors.New("архив повреждён")

// File — файл для упаковки: имя в архиве и путь на диске.
type File struct {
	Name string
	Path string
}

// Sum считает SHA-256 файла.
func Sum(path string) (string, error) {
	f, err := os.Open(path) //nolint:gosec // путь задаётся вызывающим
	if err != nil {
		return "", err
	}

	defer func() { _ = f.Close() }()

	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}

// Pack записывает архив tar.gz: сначала meta.json, затем files. Запись идёт во
// временный файл рядом с out и завершается переименованием, поэтому недописанный
// архив не остаётся. Существующий out не перезаписывается.
func Pack(out string, meta *Meta, files []File) error {
	if _, err := os.Lstat(out); err == nil {
		return fmt.Errorf("%s уже существует, перезапись запрещена", out)
	}

	data, err := meta.Encode()
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(out), ".gir-bundle-*.tmp")
	if err != nil {
		return err
	}

	name := tmp.Name()
	ok := false

	defer func() {
		if !ok {
			_ = os.Remove(name)
		}
	}()

	gz := gzip.NewWriter(tmp)
	tw := tar.NewWriter(gz)

	if err = writeEntry(tw, MetaName, int64(len(data)), strings.NewReader(string(data))); err != nil {
		_ = tmp.Close()
		return err
	}

	for _, f := range files {
		if err = addFile(tw, f); err != nil {
			_ = tmp.Close()
			return err
		}
	}

	if err = tw.Close(); err != nil {
		_ = tmp.Close()
		return err
	}

	if err = gz.Close(); err != nil {
		_ = tmp.Close()
		return err
	}

	if err = tmp.Close(); err != nil {
		return err
	}

	if err = os.Chmod(name, 0o644); err != nil { //nolint:gosec // архив предназначен для переноса
		return err
	}

	if err = os.Rename(name, out); err != nil {
		return err
	}

	ok = true

	return nil
}

func addFile(tw *tar.Writer, f File) error {
	src, err := os.Open(f.Path) //nolint:gosec // путь задаётся вызывающим
	if err != nil {
		return err
	}

	defer func() { _ = src.Close() }()

	fi, err := src.Stat()
	if err != nil {
		return err
	}

	return writeEntry(tw, f.Name, fi.Size(), src)
}

func writeEntry(tw *tar.Writer, name string, size int64, r io.Reader) error {
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: size, Typeflag: tar.TypeReg}); err != nil {
		return err
	}

	_, err := io.Copy(tw, r)

	return err
}

// Unpack распаковывает архив в пустой каталог dest и проверяет его: допустимые имена
// файлов, отсутствие лишних и недостающих, контрольные суммы. Возвращает метаданные.
// Ошибки целостности оборачивают ErrCorrupt.
func Unpack(archive, dest string) (*Meta, error) {
	f, err := os.Open(archive) //nolint:gosec // путь от пользователя
	if err != nil {
		return nil, err
	}

	defer func() { _ = f.Close() }()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("%w: не tar.gz (%w)", ErrCorrupt, err)
	}

	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(gz)
	seen := map[string]bool{}

	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrCorrupt, err)
		}

		if h.Typeflag != tar.TypeReg {
			return nil, fmt.Errorf("%w: %q не обычный файл", ErrCorrupt, h.Name)
		}

		if h.Name != MetaName && !validFile(h.Name) {
			return nil, fmt.Errorf("%w: неожиданный файл %q", ErrCorrupt, h.Name)
		}

		if seen[h.Name] {
			return nil, fmt.Errorf("%w: файл %q повторяется", ErrCorrupt, h.Name)
		}

		seen[h.Name] = true

		if err = extract(tr, filepath.Join(dest, filepath.FromSlash(h.Name)), limitFor(h.Name)); err != nil {
			return nil, fmt.Errorf("%w: %s: %w", ErrCorrupt, h.Name, err)
		}
	}

	return checkContents(dest, seen)
}

func limitFor(name string) int64 {
	switch name {
	case MetaName:
		return maxMetaSize
	case ManifestName:
		return maxManifestSize
	}

	return -1
}

func extract(r io.Reader, path string, limit int64) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}

	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // имя проверено validFile
	if err != nil {
		return err
	}

	if limit >= 0 {
		r = io.LimitReader(r, limit+1)
	}

	n, err := io.Copy(out, r)
	if cerr := out.Close(); err == nil {
		err = cerr
	}

	if err == nil && limit >= 0 && n > limit {
		err = errors.New("файл слишком большой")
	}

	return err
}

func checkContents(dest string, seen map[string]bool) (*Meta, error) {
	if !seen[MetaName] {
		return nil, fmt.Errorf("%w: нет %s", ErrCorrupt, MetaName)
	}

	data, err := os.ReadFile(filepath.Join(dest, MetaName)) //nolint:gosec // файл только что распакован
	if err != nil {
		return nil, err
	}

	meta, err := ParseMeta(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCorrupt, err)
	}

	for name := range seen {
		if _, ok := meta.Files[name]; !ok && name != MetaName {
			return nil, fmt.Errorf("%w: файл %s не указан в метаданных", ErrCorrupt, name)
		}
	}

	for name, want := range meta.Files {
		if !seen[name] {
			return nil, fmt.Errorf("%w: нет файла %s", ErrCorrupt, name)
		}

		got, err := Sum(filepath.Join(dest, filepath.FromSlash(name)))
		if err != nil {
			return nil, err
		}

		if got != want {
			return nil, fmt.Errorf("%w: контрольная сумма %s не совпадает", ErrCorrupt, name)
		}
	}

	return meta, nil
}
