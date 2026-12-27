package history

import (
	"context"
	"fmt"
	"os"
	"syscall"
)

// Restore fills the vault at dir from main in o's repository, if dir is
// empty and the repository has a main, and reports whether it did. The vault
// is built in temp and moved in whole, so one cut off leaves dir empty and
// the next start tries again. temp must be on dir's file system.
func Restore(ctx context.Context, jjPath, dir, temp string, o MirrorOptions) (bool, error) {
	if entries, err := os.ReadDir(dir); err != nil || len(entries) > 0 {
		return false, err
	}
	built, err := os.MkdirTemp(temp, "restore-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(built)
	repo, err := Open(ctx, jjPath, built, o.Limit)
	if err != nil {
		return false, err
	}
	m, err := NewMirror(repo, o)
	if err != nil {
		return false, err
	}
	m.opts.Logger.Info("the vault is empty, looking for one in the repository", "url", o.URL)
	if err := m.fetch(ctx); err != nil {
		return false, err
	}
	root, err := repo.tip(ctx)
	if err != nil {
		return false, err
	}
	main, _, err := m.remoteMain(ctx, root)
	if err != nil || main == "" {
		return false, err
	}
	if _, err := repo.mutate(ctx, "new", main); err != nil {
		return false, fmt.Errorf("could not write the files: %w", err)
	}
	// os.Rename refuses a directory that exists. This replaces an empty one
	// in one step, and fails if it is no longer empty.
	if err := syscall.Rename(built, dir); err != nil {
		return false, fmt.Errorf("could not move the restored vault to %s: %w", dir, err)
	}
	m.opts.Logger.Info("vault restored", "url", o.URL, "commit", main)
	return true, nil
}
