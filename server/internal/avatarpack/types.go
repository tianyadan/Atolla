package avatarpack

const (
	SchemaV1            = "atolla.avatar-pack.v1"
	FramesPerAction     = 8
	MaxArchiveBytes     = 12 << 20
	MaxExtractedBytes   = 40 << 20
	MaxFiles            = 100
	MaxCompressionRatio = 200
)

var Actions = []string{"idle", "typing", "sleep", "eat", "alert", "error", "celebrate", "ponder", "coding"}

type Manifest struct {
	Schema          string   `json:"schema"`
	Name            string   `json:"name"`
	Version         string   `json:"version"`
	Author          string   `json:"author"`
	License         string   `json:"license"`
	FrameSize       int      `json:"frameSize"`
	FramesPerAction int      `json:"framesPerAction"`
	Actions         []string `json:"actions"`
}

type BuildResult struct {
	Manifest        Manifest          `json:"manifest"`
	PackageChecksum string            `json:"package_checksum"`
	FileChecksums   map[string]string `json:"file_checksums"`
	OutputDir       string            `json:"output_dir"`
	SizeBytes       int64             `json:"size_bytes"`
}
