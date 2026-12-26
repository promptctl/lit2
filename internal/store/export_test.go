package store

import (
	"github.com/promptctl/lit2/internal/files"
	"github.com/promptctl/lit2/internal/git"
)

// The store's seams for its own tests alone: the handle DiskPorts made,
// for the subtests that write a log's raw bytes, and a gate around it;
// lit's repository behind the ports; and where both live on disk, for the
// tests that query git and the filesystem.

// FilesOf is the files handle p's store runs over.
func FilesOf(p Ports) files.Files { return p.files }

// WithFiles is p with its logs in f.
func WithFiles(p Ports, f files.Files) Ports {
	p.files = f
	return p
}

// WithRefs is p with lit's repository's refs read and replaced through r.
func WithRefs(p Ports, r git.Refs) Ports {
	p.refs = r
	return p
}

// RepositoryDir is lit's repository of at's clone, as DiskPorts opens it.
func RepositoryDir(at git.Checkout) string { return locate(at).repo.Path() }

// StoreDir is the directory of at's clone's store, which lit's repository
// is in, as DiskPorts opens it.
func StoreDir(at git.Checkout) files.Dir { return locate(at).repo.Parent() }

// RepositoryOf is lit's repository p's store runs over.
func RepositoryOf(p Ports) (git.Objects, git.Refs) { return p.objects, p.refs }
