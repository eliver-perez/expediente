package backups

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gestor-documental/internal/libraries"
)

func pathsOverlap(a, b string) bool {
	// Existing paths are also compared by filesystem identity below. Treat
	// potentially case-insensitive paths conservatively before they exist.
	return isWithin(strings.ToLower(a), strings.ToLower(b)) || isWithin(strings.ToLower(b), strings.ToLower(a))
}

// Resolve all candidates, including roots left at their original paths.
func (s *Service) resolveRoots(ctx context.Context, op Operation, kind string, roots map[string]*restoreRoot) error {
	byPath := make(map[string]*restoreRoot, len(roots))
	byIdentity := make(map[string]*restoreRoot, len(roots))
	for _, root := range roots {
		if err := ctx.Err(); err != nil {
			return err
		}
		root.NewPath, root.Identity, root.Verified = "", "", false
		if root.Status == "superseded" {
			continue
		}
		path := root.OldPath
		mapped := op.Mappings[root.ID]
		projected := kind == "full" && root.Source == "managed"
		if projected {
			path = filepath.Join(op.Destination, "aidex-restore-"+op.ID, root.ID)
		} else if mapped != "" {
			path = mapped
		}
		canonical, id, sensitive := path, "", true
		err := safeDirectory(path)
		if err == nil {
			canonical, id, sensitive, err = libraries.InspectRestoreDirectory(path)
		}
		if err != nil && !projected {
			if mapped != "" {
				return fmt.Errorf("root mapping is not an accessible directory: %w", err)
			}
			// A missing Windows root on Unix, for example, remains inaccessible.
			continue
		}
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if pathsOverlap(s.Config.StateDirectory, canonical) || pathsOverlap(s.Config.PrivateUploadDirectory(), canonical) ||
			(!projected && op.Destination != "" && pathsOverlap(op.Destination, canonical)) {
			if mapped == "" && !projected && op.Destination == "" {
				continue
			}
			return fmt.Errorf("root mapping overlaps private application data or restore destination")
		}
		root.NewPath, root.Identity, root.Sensitive, root.Verified = canonical, id, sensitive, id != ""
		key := strings.ToLower(filepath.Clean(canonical))
		if byPath[key] != nil || id != "" && byIdentity[id] != nil {
			return fmt.Errorf("restore roots refer to the same directory")
		}
		byPath[key] = root
		if id != "" {
			byIdentity[id] = root
		}
	}
	ancestors := map[string]string{}
	for _, root := range byPath {
		for path := root.NewPath; filepath.Dir(path) != path; {
			path = filepath.Dir(path)
			if other := byPath[strings.ToLower(path)]; other != nil && other.LibraryID != root.LibraryID {
				return fmt.Errorf("restore roots overlap across libraries")
			}
			id, ok := ancestors[path]
			if !ok {
				id, _ = libraries.InspectRestoreFile(path)
				ancestors[path] = id
			}
			if other := byIdentity[id]; other != nil && other.LibraryID != root.LibraryID {
				return fmt.Errorf("restore roots overlap across libraries")
			}
		}
	}
	return nil
}
