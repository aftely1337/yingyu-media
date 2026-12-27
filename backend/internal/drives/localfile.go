package drives

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// PublishLocalFile moves a completed temporary file into a destination. The
// normal path is an atomic rename; a cross-filesystem move is copied to a
// destination-side temporary file and renamed only after it is synced.
func PublishLocalFile(ctx context.Context, sourcePath, destinationPath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Link(sourcePath, destinationPath); err == nil {
		if err := os.Remove(sourcePath); err != nil && !os.IsNotExist(err) {
			_ = os.Remove(destinationPath)
			return err
		}
		return nil
	} else if !errors.Is(err, syscall.EXDEV) {
		if errors.Is(err, os.ErrExist) {
			return os.ErrExist
		}
		return err
	}

	destinationDir := filepath.Dir(destinationPath)
	tmp, err := os.CreateTemp(destinationDir, ".remote-publish-*.part")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}

	source, err := os.Open(sourcePath)
	if err != nil {
		cleanup()
		return err
	}
	buffer := make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			_ = source.Close()
			cleanup()
			return err
		}
		n, readErr := source.Read(buffer)
		if n > 0 {
			written, writeErr := tmp.Write(buffer[:n])
			if writeErr != nil {
				_ = source.Close()
				cleanup()
				return writeErr
			}
			if written != n {
				_ = source.Close()
				cleanup()
				return io.ErrShortWrite
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			_ = source.Close()
			cleanup()
			return readErr
		}
	}
	if err := source.Close(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Link(tmpPath, destinationPath); err != nil {
		_ = os.Remove(tmpPath)
		if errors.Is(err, os.ErrExist) {
			return os.ErrExist
		}
		return err
	}
	if err := os.Remove(tmpPath); err != nil && !os.IsNotExist(err) {
		_ = os.Remove(destinationPath)
		return err
	}
	if err := os.Remove(sourcePath); err != nil && !os.IsNotExist(err) {
		_ = os.Remove(destinationPath)
		return err
	}
	return nil
}
