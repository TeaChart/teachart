// Copyright © 2026 TeaChart Authors

package repo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
)

const cacheLockRetry = 50 * time.Millisecond

// withCacheLock runs fn while holding the inter-process lock of the cached repository in dir.
// The lock file is never removed, because a waiter could then lock a different file than a newcomer.
func withCacheLock(ctx context.Context, dir string, fn func() error) (err error) {
	lock := flock.New(dir+".lock", flock.SetFlag(os.O_CREATE|os.O_RDWR), flock.SetPermissions(0600))
	if _, err := lock.TryLockContext(ctx, cacheLockRetry); err != nil {
		return fmt.Errorf("lock Git dependency cache: %w", err)
	}
	defer func() {
		if unlockErr := lock.Unlock(); unlockErr != nil {
			err = errors.Join(err, fmt.Errorf("unlock Git dependency cache: %w", unlockErr))
		}
	}()

	marker := dir + ".busy"
	file, err := os.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	switch {
	case errors.Is(err, fs.ErrExist):
		// The previous holder was killed and may have left a broken repository.
		if err := os.RemoveAll(dir); err != nil {
			return fmt.Errorf("reset Git dependency cache: %w", err)
		}
	case err != nil:
		return fmt.Errorf("mark Git dependency cache: %w", err)
	default:
		if err := file.Close(); err != nil {
			return fmt.Errorf("mark Git dependency cache: %w", err)
		}
	}
	defer func() {
		if removeErr := os.Remove(marker); removeErr != nil {
			err = errors.Join(err, fmt.Errorf("unmark Git dependency cache: %w", removeErr))
		}
	}()
	return fn()
}

// copyCheckout copies the worktree in src, without its .git, into the existing directory dst.
func copyCheckout(ctx context.Context, src, dst string) error {
	return filepath.WalkDir(src, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		switch {
		case rel == ".":
			return nil
		case rel == ".git":
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		case entry.IsDir():
			return os.Mkdir(target, 0700)
		case entry.Type() == fs.ModeSymlink:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		case entry.Type().IsRegular():
			return copyFile(path, target)
		default:
			return fmt.Errorf("unsupported file type: %s", path)
		}
	})
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm()|0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}
