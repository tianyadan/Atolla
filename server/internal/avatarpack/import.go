package avatarpack

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/google/uuid"
)

func ProcessZIP(ctx context.Context, archive io.ReaderAt, archiveSize int64, stagingRoot string) (result BuildResult, err error) {
	if archiveSize <= 0 || archiveSize > MaxArchiveBytes {
		return result, fmt.Errorf("avatar ZIP must not exceed 12 MB")
	}
	zr, err := zip.NewReader(archive, archiveSize)
	if err != nil {
		return result, fmt.Errorf("invalid ZIP: %w", err)
	}
	if len(zr.File) > MaxFiles {
		return result, fmt.Errorf("ZIP contains more than %d files", MaxFiles)
	}
	entries := make(map[string]*zip.File, len(zr.File))
	caseNames := make(map[string]string, len(zr.File))
	var extracted uint64
	for _, file := range zr.File {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		name := strings.ReplaceAll(file.Name, "\\", "/")
		clean := path.Clean(name)
		if name == "" || strings.HasPrefix(name, "/") || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || clean != name {
			return result, fmt.Errorf("unsafe path %q", file.Name)
		}
		if file.FileInfo().IsDir() {
			continue
		}
		if !file.FileInfo().Mode().IsRegular() {
			return result, fmt.Errorf("unsupported link or special file %q", file.Name)
		}
		lower := strings.ToLower(clean)
		if previous, ok := caseNames[lower]; ok {
			return result, fmt.Errorf("duplicate or case-conflicting paths %q and %q", previous, clean)
		}
		caseNames[lower] = clean
		entries[clean] = file
		extracted += file.UncompressedSize64
		if extracted > MaxExtractedBytes {
			return result, fmt.Errorf("ZIP expands beyond 40 MB")
		}
		if file.UncompressedSize64 > 0 && file.CompressedSize64 > 0 && file.UncompressedSize64/file.CompressedSize64 > MaxCompressionRatio {
			return result, fmt.Errorf("suspicious compression ratio for %s", clean)
		}
	}

	manifestFile := entries["manifest.json"]
	if manifestFile == nil {
		return result, fmt.Errorf("manifest.json is required")
	}
	manifestRaw, err := readZipFile(manifestFile, 128<<10)
	if err != nil {
		return result, fmt.Errorf("read manifest.json: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(manifestRaw))
	dec.DisallowUnknownFields()
	var manifest Manifest
	if err := dec.Decode(&manifest); err != nil {
		return result, fmt.Errorf("invalid manifest.json: %w", err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return result, fmt.Errorf("invalid manifest.json: trailing content")
	}
	if err := validateManifest(manifest); err != nil {
		return result, err
	}

	expected := map[string]bool{"manifest.json": true}
	frames := make(map[string][]image.Image, len(Actions))
	for _, action := range Actions {
		frames[action] = make([]image.Image, FramesPerAction)
		for index := 0; index < FramesPerAction; index++ {
			name := fmt.Sprintf("frames/%s/%03d.png", action, index)
			expected[name] = true
			file := entries[name]
			if file == nil {
				return result, fmt.Errorf("missing %s", name)
			}
			raw, readErr := readZipFile(file, 2<<20)
			if readErr != nil {
				return result, fmt.Errorf("read %s: %w", name, readErr)
			}
			if len(raw) < 26 || !bytes.Equal(raw[:8], []byte("\x89PNG\r\n\x1a\n")) || raw[25] != 6 || bytes.Contains(raw, []byte("acTL")) {
				return result, fmt.Errorf("%s must be a non-animated RGBA PNG", name)
			}
			img, decodeErr := png.Decode(bytes.NewReader(raw))
			if decodeErr != nil {
				return result, fmt.Errorf("decode %s: %w", name, decodeErr)
			}
			if img.Bounds().Dx() != manifest.FrameSize || img.Bounds().Dy() != manifest.FrameSize {
				return result, fmt.Errorf("%s size is %dx%d, expected %dx%d", name, img.Bounds().Dx(), img.Bounds().Dy(), manifest.FrameSize, manifest.FrameSize)
			}
			frames[action][index] = img
		}
	}
	for name := range entries {
		if !expected[name] {
			return result, fmt.Errorf("unexpected file %s", name)
		}
	}

	outputDir := filepath.Join(stagingRoot, "avatar-pack-"+uuid.NewString())
	if err := os.MkdirAll(outputDir, 0o700); err != nil {
		return result, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(outputDir)
		}
	}()
	manifestJSON, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return result, err
	}
	manifestJSON = append(manifestJSON, '\n')
	outputs := map[string][]byte{"manifest.json": manifestJSON}
	preview := scaleNearest(frames["idle"][0], 48)
	if outputs["preview.png"], err = encodePNG(preview); err != nil {
		return result, err
	}
	for _, size := range []int{16, 32, 48} {
		name := fmt.Sprintf("sprite@%d.png", size)
		if outputs[name], err = encodePNG(composeSprite(frames, size)); err != nil {
			return result, err
		}
	}
	ordered := []string{"manifest.json", "preview.png", "sprite@16.png", "sprite@32.png", "sprite@48.png"}
	checksums := make(map[string]string, len(ordered))
	packageHash := sha256.New()
	var total int64
	for _, name := range ordered {
		raw := outputs[name]
		digest := sha256.Sum256(raw)
		checksums[name] = hex.EncodeToString(digest[:])
		_, _ = packageHash.Write([]byte(name))
		_, _ = packageHash.Write([]byte{0})
		_, _ = packageHash.Write(digest[:])
		if err := os.WriteFile(filepath.Join(outputDir, name), raw, 0o600); err != nil {
			return result, err
		}
		total += int64(len(raw))
	}
	committed = true
	return BuildResult{Manifest: manifest, PackageChecksum: hex.EncodeToString(packageHash.Sum(nil)), FileChecksums: checksums, OutputDir: outputDir, SizeBytes: total}, nil
}

func validateManifest(manifest Manifest) error {
	if manifest.Schema != SchemaV1 {
		return fmt.Errorf("schema must be %s", SchemaV1)
	}
	if strings.TrimSpace(manifest.Name) == "" || strings.TrimSpace(manifest.Version) == "" {
		return fmt.Errorf("manifest name and version are required")
	}
	if len([]rune(manifest.Name)) > 128 || len(manifest.Author) > 128 || len(manifest.License) > 255 || len(manifest.Version) > 64 {
		return fmt.Errorf("manifest metadata is too long")
	}
	if manifest.FrameSize != 16 && manifest.FrameSize != 32 && manifest.FrameSize != 48 {
		return fmt.Errorf("frameSize must be 16, 32, or 48")
	}
	if manifest.FramesPerAction != FramesPerAction {
		return fmt.Errorf("framesPerAction must be %d", FramesPerAction)
	}
	if !reflect.DeepEqual(manifest.Actions, Actions) {
		return fmt.Errorf("actions must exactly match %s", strings.Join(Actions, ","))
	}
	return nil
}

func readZipFile(file *zip.File, max int64) ([]byte, error) {
	r, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	raw, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > max {
		return nil, fmt.Errorf("file exceeds %d bytes", max)
	}
	return raw, nil
}

func encodePNG(img image.Image) ([]byte, error) {
	var out bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// deterministicKeys is kept private to make checksum ordering explicit in tests and reviews.
func deterministicKeys(values map[string][]byte) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
