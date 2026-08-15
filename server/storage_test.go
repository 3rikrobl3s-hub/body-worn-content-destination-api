package server

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type failAfterReader struct {
	remain int
}

func (f *failAfterReader) Read(p []byte) (int, error) {
	if f.remain <= 0 {
		return 0, errors.New("read failed")
	}
	n := len(p)
	if n > f.remain {
		n = f.remain
	}
	for i := 0; i < n; i++ {
		p[i] = 'x'
	}
	f.remain -= n
	return n, nil
}

func TestLocalStorageCreateAndWrite(t *testing.T) {
	root, clean := getStorageLocation(t)
	defer clean()
	store := NewLocalStorage(root)

	created, err := store.CreateContainer("rec1")
	if err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Fatal("expected container to be created")
	}
	created, err = store.CreateContainer("rec1")
	if err != nil {
		t.Fatal(err)
	}
	if created {
		t.Fatal("expected duplicate container to be accepted, not created")
	}

	sum, err := store.WriteObject("rec1", "clip.mkv", strings.NewReader("clip-bytes"), "")
	if err != nil {
		t.Fatal(err)
	}
	want := md5Hex("clip-bytes")
	if sum != want {
		t.Fatalf("etag %s want %s", sum, want)
	}
	got, err := store.ReadFile("rec1/clip.mkv")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "clip-bytes" {
		t.Fatalf("got %q", got)
	}
	st, err := os.Stat(filepath.Join(root, "rec1", "clip.mkv"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() == 0777 {
		t.Fatal("refused 0777 object mode")
	}
}

func TestLocalStorageAtomicWriteLeavesNoPartial(t *testing.T) {
	root, clean := getStorageLocation(t)
	defer clean()
	store := NewLocalStorage(root)
	if _, err := store.CreateContainer("rec1"); err != nil {
		t.Fatal(err)
	}

	_, err := store.WriteObject("rec1", "clip.mkv", &failAfterReader{remain: 4}, "")
	if err == nil {
		t.Fatal("expected write failure")
	}
	if store.Exists("rec1/clip.mkv") {
		t.Fatal("partial object must not be visible at the final path")
	}
	entries, err := os.ReadDir(filepath.Join(root, "rec1"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), ".tmp-") {
			t.Fatalf("unexpected leftover file %s", e.Name())
		}
	}
}

func TestLocalStorageIntegrityCheck(t *testing.T) {
	root, clean := getStorageLocation(t)
	defer clean()
	store := NewLocalStorage(root)
	if _, err := store.CreateContainer("rec1"); err != nil {
		t.Fatal(err)
	}

	_, err := store.WriteObject("rec1", "clip.mkv", strings.NewReader("hello"), "deadbeef")
	if !errors.Is(err, ErrIntegrityMismatch) {
		t.Fatalf("expected integrity error, got %v", err)
	}
	if store.Exists("rec1/clip.mkv") {
		t.Fatal("failed integrity check must not leave a complete-looking clip")
	}

	sum, err := store.WriteObject("rec1", "clip.mkv", strings.NewReader("hello"), md5Hex("hello"))
	if err != nil {
		t.Fatal(err)
	}
	if sum != md5Hex("hello") {
		t.Fatalf("got %s", sum)
	}
}

func TestLocalStorageWriteObjectMissingContainer(t *testing.T) {
	root, clean := getStorageLocation(t)
	defer clean()
	store := NewLocalStorage(root)
	_, err := store.WriteObject("missing", "clip.mkv", strings.NewReader("x"), "")
	if !errors.Is(err, ErrContainerNotFound) {
		t.Fatalf("expected container not found, got %v", err)
	}
}

func TestLocalStorageCompleteMarker(t *testing.T) {
	root, clean := getStorageLocation(t)
	defer clean()
	store := NewLocalStorage(root)
	if _, err := store.CreateContainer("rec1"); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteCompleteMarker("rec1"); err != nil {
		t.Fatal(err)
	}
	if !store.Exists("rec1/complete") {
		t.Fatal("complete marker missing")
	}
	st, err := os.Stat(filepath.Join(root, "rec1", "complete"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() != 0 {
		t.Fatalf("complete marker should be empty, got %d", st.Size())
	}
}

func TestLocalStorageHealthCheck(t *testing.T) {
	root, clean := getStorageLocation(t)
	defer clean()
	store := NewLocalStorage(root)
	if err := store.HealthCheck(); err != nil {
		t.Fatal(err)
	}
}

func TestAtomicWriteFileReplace(t *testing.T) {
	root, clean := getStorageLocation(t)
	defer clean()
	dest := filepath.Join(root, "meta.json")
	if err := atomicWriteFile(dest, []byte(`{"a":"1"}`)); err != nil {
		t.Fatal(err)
	}
	if err := atomicWriteFile(dest, []byte(`{"a":"2"}`)); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"a":"2"}` {
		t.Fatalf("got %s", got)
	}
}

func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}
