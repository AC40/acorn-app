package backup

import (
	"io/fs"
	"path/filepath"
	"sort"
	"syscall"
)

const (
	kb = 1 << 10
	mb = 1 << 20
	gb = 1 << 30
)

// Disk is the room on the disk that holds the data folder.
type Disk struct {
	Total int64 `json:"total"`
	Free  int64 `json:"free"`
	// Level is ok, low or critical.
	Level string `json:"level"`
	// WarnBelow is the free space below which Level is low.
	WarnBelow int64 `json:"warnBelow"`
}

// Disk levels.
const (
	DiskOK       = "ok"
	DiskLow      = "low"
	DiskCritical = "critical"
)

// ReadDisk asks the system for the room on the disk of dir.
func ReadDisk(dir string) (Disk, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return Disk{}, err
	}
	bs := int64(st.Bsize)
	return grade(int64(st.Blocks)*bs, int64(st.Bavail)*bs), nil
}

// grade warns below 5% of the disk, but not above 10 GB (a large disk is
// fine then) and not below 1 GB.
func grade(total, free int64) Disk {
	warn := min(max(total/20, gb), 10*gb)
	d := Disk{Total: total, Free: free, WarnBelow: warn, Level: DiskOK}
	switch {
	case free < critical(warn):
		d.Level = DiskCritical
	case free < warn:
		d.Level = DiskLow
	}
	return d
}

func critical(warn int64) int64 { return max(warn/5, 500*mb) }

// Reserve is the room a backup or a restore always leaves free: Acorn itself
// has to go on writing.
func (d Disk) Reserve() int64 { return critical(d.WarnBelow) }

// Part is what one kind of data takes on the disk.
type Part struct {
	Kind  string `json:"kind"`
	Bytes int64  `json:"bytes"`
}

// partOf names the kind of a file or folder of the data folder.
func partOf(name string) string {
	switch name {
	case "acorn.db", "acorn.db-wal", "acorn.db-shm":
		return "database"
	case "bots", "shared", "uploads", "agents", "archive", "voice":
		return name
	case Folder, "backup":
		return "backups"
	}
	return "other"
}

// Usage measures the data folder by kind, largest first.
func Usage(dataDir string) []Part {
	sizes := map[string]int64{}
	_ = filepath.WalkDir(dataDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(dataDir, p)
		sizes[partOf(topOf(rel))] += onDisk(fi)
		return nil
	})
	out := []Part{}
	for k, n := range sizes {
		if n > 0 {
			out = append(out, Part{k, n})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Bytes != out[j].Bytes {
			return out[i].Bytes > out[j].Bytes
		}
		return out[i].Kind < out[j].Kind
	})
	return out
}

func topOf(rel string) string {
	for {
		dir := filepath.Dir(rel)
		if dir == "." {
			return rel
		}
		rel = dir
	}
}

func onDisk(fi fs.FileInfo) int64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int64(st.Blocks) * 512
	}
	return fi.Size()
}
