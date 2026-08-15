package server

import (
	"errors"
	"io"
	"os"
	"syscall"
)

const (
	dirPerm  os.FileMode = 0755
	filePerm os.FileMode = 0644

	CompleteMarkerName = "complete"
	queueDirName       = ".ingest-queue"
)

var (
	ErrNotFound            = os.ErrNotExist
	ErrInsufficientStorage = errors.New("insufficient storage")
	ErrIntegrityMismatch   = errors.New("object integrity check failed")
	ErrContainerNotFound   = errors.New("container not found")
)

// Storage is the local ingest buffer used by the Swift handlers.
// Object bytes are always written here first (never in-place to the final path).
type Storage interface {
	CreateContainer(name string) (created bool, err error)
	ContainerExists(name string) bool
	WriteObject(container, object string, r io.Reader, expectedMD5Hex string) (md5Hex string, err error)
	ReadFile(relPath string) ([]byte, error)
	WriteFileAtomic(relPath string, data []byte) error
	Exists(relPath string) bool
	Open(relPath string) (io.ReadCloser, int64, error)
	ListObjects(container string) ([]string, error)
	ListContainers() ([]string, error)
	WriteCompleteMarker(container string) error
	HealthCheck() error
	Root() string
}

func mapStorageError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrIntegrityMismatch) || errors.Is(err, ErrInsufficientStorage) || errors.Is(err, ErrContainerNotFound) {
		return err
	}
	if os.IsNotExist(err) {
		return ErrContainerNotFound
	}
	var pe *os.PathError
	if errors.As(err, &pe) {
		if pe.Err == syscall.ENOSPC {
			return ErrInsufficientStorage
		}
		if os.IsNotExist(pe) || errors.Is(pe.Err, os.ErrNotExist) {
			return ErrContainerNotFound
		}
	}
	return err
}
