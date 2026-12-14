package model

type Identity struct {
	Error    string  `yaml:"error,omitempty"`
	Path     string  `yaml:"path"`
	Size     int64   `yaml:"size"`
	Created  *string `yaml:"created"`
	Modified string  `yaml:"modified"`
}
type File struct {
	Identity            `yaml:",inline"`
	Blob                string  `yaml:"blob,omitempty"` // Legacy input only.
	Chunks              []Chunk `yaml:"chunks,omitempty"`
	ChunkManifestSHA256 string  `yaml:"chunk_manifest_sha256,omitempty"`
}
type SessionSource struct {
	Path   string `yaml:"path"`
	Status string `yaml:"status"`
}

type Session struct {
	Client  string `yaml:"client,omitempty"`
	Comment string `yaml:"comment,omitempty"`
	Status  string `yaml:"status,omitempty"`
	// Source identifies a single-file backup; Directory remains the restore root.
	Source    string          `yaml:"source,omitempty"`
	Sources   []SessionSource `yaml:"sources,omitempty"`
	Version   string          `yaml:"version,omitempty"`
	Platform  string          `yaml:"platform,omitempty"`
	Directory string          `yaml:"directory"`
	Started   string          `yaml:"started"`
	Files     []string        `yaml:"files"`
	Errors    []string        `yaml:"errors,omitempty"`
}
type ReferenceFile struct {
	Failed bool   `yaml:"failed,omitempty"`
	ID     string `yaml:"id"`
	Path   string `yaml:"path"`
	Size   int64  `yaml:"size"`
}

const ReferenceFormat = 1

type Reference struct {
	Client    string   `yaml:"client,omitempty"`
	Version   string   `yaml:"version,omitempty"`
	Comment   string   `yaml:"comment,omitempty"`
	Status    string   `yaml:"status,omitempty"`
	Errors    []string `yaml:"errors,omitempty"`
	Format    int      `yaml:"format,omitempty"`
	Directory string   `yaml:"directory"`
	Started   string   `yaml:"started"`
	Session   string   `yaml:"session"`
	// nil means a legacy reference; a pointer to an empty slice means an indexed empty session.
	Files *[]ReferenceFile `yaml:"files,omitempty"`
}

func (s Session) CompletionStatus() string {
	if s.Status != "" {
		return s.Status
	}
	if len(s.Errors) > 0 {
		return "completed_with_errors"
	}
	return "completed"
}
