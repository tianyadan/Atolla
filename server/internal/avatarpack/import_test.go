package avatarpack

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makePackZIP(t *testing.T, mutate func(*Manifest, map[string][]byte)) []byte {
	t.Helper()
	manifest := Manifest{Schema: SchemaV1, Name: "测试水母", Version: "1.0.0", Author: "test", License: "personal-use", FrameSize: 16, FramesPerAction: 8, Actions: append([]string(nil), Actions...)}
	files := map[string][]byte{}
	for actionIndex, action := range Actions {
		for frame := 0; frame < FramesPerAction; frame++ {
			img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
			img.SetNRGBA(0, 0, color.NRGBA{R: uint8(actionIndex + 1), G: uint8(frame + 1), B: 200, A: 255})
			var raw bytes.Buffer
			if err := png.Encode(&raw, img); err != nil {
				t.Fatal(err)
			}
			files[filepath.ToSlash(filepath.Join("frames", action, frameName(frame)))] = raw.Bytes()
		}
	}
	if mutate != nil {
		mutate(&manifest, files)
	}
	manifestRaw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	w, _ := zw.Create("manifest.json")
	_, _ = w.Write(manifestRaw)
	for name, raw := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(raw)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func frameName(frame int) string { return string([]byte{'0', '0', byte('0' + frame)}) + ".png" }

func transformPackZIP(t *testing.T, raw []byte, transform func(string, []byte) []byte, extras func(*zip.Writer)) []byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, file := range zr.File {
		r, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		_ = r.Close()
		if err != nil {
			t.Fatal(err)
		}
		if transform != nil {
			data = transform(file.Name, data)
		}
		w, err := zw.Create(file.Name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(data)
	}
	if extras != nil {
		extras(zw)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestProcessZIPBuildsDeterministicSprites(t *testing.T) {
	raw := makePackZIP(t, nil)
	result, err := ProcessZIP(context.Background(), bytes.NewReader(raw), int64(len(raw)), t.TempDir())
	if err != nil {
		t.Fatalf("ProcessZIP: %v", err)
	}
	if result.PackageChecksum == "" || len(result.FileChecksums) != 5 {
		t.Fatalf("checksums=%q %+v", result.PackageChecksum, result.FileChecksums)
	}
	for scale, want := range map[int]image.Point{16: {128, 144}, 32: {256, 288}, 48: {384, 432}} {
		f, err := os.Open(filepath.Join(result.OutputDir, "sprite@"+strings.TrimSpace(frameScale(scale))+".png"))
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := png.DecodeConfig(f)
		_ = f.Close()
		if err != nil || cfg.Width != want.X || cfg.Height != want.Y {
			t.Fatalf("scale=%d cfg=%+v err=%v", scale, cfg, err)
		}
	}
	result2, err := ProcessZIP(context.Background(), bytes.NewReader(raw), int64(len(raw)), t.TempDir())
	if err != nil || result2.PackageChecksum != result.PackageChecksum {
		t.Fatalf("checksum unstable: %q %q err=%v", result.PackageChecksum, result2.PackageChecksum, err)
	}
}

func frameScale(scale int) string {
	if scale == 16 {
		return "16"
	}
	if scale == 32 {
		return "32"
	}
	return "48"
}

func TestProcessZIPRejectsUnsafeAndInvalidInputs(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Manifest, map[string][]byte)
		want   string
	}{
		{"missing-frame", func(_ *Manifest, files map[string][]byte) { delete(files, "frames/coding/007.png") }, "coding/007.png"},
		{"extra-file", func(_ *Manifest, files map[string][]byte) { files["notes.txt"] = []byte("x") }, "unexpected file"},
		{"traversal", func(_ *Manifest, files map[string][]byte) { files["../escape.png"] = []byte("x") }, "unsafe path"},
		{"wrong-size", func(m *Manifest, _ map[string][]byte) { m.FrameSize = 48 }, "size"},
		{"wrong-actions", func(m *Manifest, _ map[string][]byte) { m.Actions[0] = "walk" }, "actions"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := makePackZIP(t, tt.mutate)
			_, err := ProcessZIP(context.Background(), bytes.NewReader(raw), int64(len(raw)), t.TempDir())
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tt.want)) {
				t.Fatalf("err=%v want contains %q", err, tt.want)
			}
		})
	}
}

func TestProcessZIPRejectsArchiveLimit(t *testing.T) {
	raw := makePackZIP(t, nil)
	_, err := ProcessZIP(context.Background(), bytes.NewReader(raw), MaxArchiveBytes+1, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "12 MB") {
		t.Fatalf("err=%v", err)
	}
}

func TestProcessZIPRejectsExpandedSecurityBoundaries(t *testing.T) {
	valid := makePackZIP(t, nil)
	palette := image.NewPaletted(image.Rect(0, 0, 16, 16), color.Palette{color.Transparent, color.White})
	var palettePNG bytes.Buffer
	if err := png.Encode(&palettePNG, palette); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		raw  func() []byte
		want string
	}{
		{"corrupt-png", func() []byte {
			return transformPackZIP(t, valid, func(name string, data []byte) []byte {
				if name == "frames/idle/000.png" {
					return []byte("broken")
				}
				return data
			}, nil)
		}, "RGBA PNG"},
		{"palette-png", func() []byte {
			return transformPackZIP(t, valid, func(name string, data []byte) []byte {
				if name == "frames/idle/000.png" {
					return palettePNG.Bytes()
				}
				return data
			}, nil)
		}, "RGBA PNG"},
		{"apng", func() []byte {
			return transformPackZIP(t, valid, func(name string, data []byte) []byte {
				if name == "frames/idle/000.png" {
					return append(append([]byte(nil), data...), []byte("acTL")...)
				}
				return data
			}, nil)
		}, "RGBA PNG"},
		{"manifest-trailing-json", func() []byte {
			return transformPackZIP(t, valid, func(name string, data []byte) []byte {
				if name == "manifest.json" {
					return append(data, []byte(` {}`)...)
				}
				return data
			}, nil)
		}, "trailing content"},
		{"absolute-path", func() []byte {
			return transformPackZIP(t, valid, nil, func(zw *zip.Writer) { w, _ := zw.Create("/absolute.png"); _, _ = w.Write([]byte("x")) })
		}, "unsafe path"},
		{"backslash-path", func() []byte {
			return transformPackZIP(t, valid, nil, func(zw *zip.Writer) { w, _ := zw.Create(`frames\\idle\\extra.png`); _, _ = w.Write([]byte("x")) })
		}, "unsafe path"},
		{"duplicate-path", func() []byte {
			return transformPackZIP(t, valid, nil, func(zw *zip.Writer) { w, _ := zw.Create("frames/idle/000.png"); _, _ = w.Write([]byte("x")) })
		}, "duplicate"},
		{"case-conflict", func() []byte {
			return transformPackZIP(t, valid, nil, func(zw *zip.Writer) { w, _ := zw.Create("FRAMES/IDLE/000.PNG"); _, _ = w.Write([]byte("x")) })
		}, "case-conflicting"},
		{"symbolic-link", func() []byte {
			return transformPackZIP(t, valid, nil, func(zw *zip.Writer) {
				header := &zip.FileHeader{Name: "frames/link.png"}
				header.SetMode(os.ModeSymlink | 0o777)
				w, _ := zw.CreateHeader(header)
				_, _ = w.Write([]byte("target"))
			})
		}, "special file"},
		{"too-many-files", func() []byte {
			return transformPackZIP(t, valid, nil, func(zw *zip.Writer) {
				for i := 0; i < 30; i++ {
					w, _ := zw.Create(fmt.Sprintf("extra/%03d.txt", i))
					_, _ = w.Write([]byte("x"))
				}
			})
		}, "more than 100"},
		{"expanded-size", func() []byte {
			return transformPackZIP(t, valid, nil, func(zw *zip.Writer) {
				w, _ := zw.Create("large.bin")
				_, _ = w.Write(make([]byte, MaxExtractedBytes+1))
			})
		}, "40 MB"},
		{"compression-ratio", func() []byte {
			return transformPackZIP(t, valid, nil, func(zw *zip.Writer) { w, _ := zw.Create("ratio.bin"); _, _ = w.Write(make([]byte, 1<<20)) })
		}, "compression ratio"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := tt.raw()
			_, err := ProcessZIP(context.Background(), bytes.NewReader(raw), int64(len(raw)), t.TempDir())
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tt.want)) {
				t.Fatalf("err=%v want contains %q", err, tt.want)
			}
		})
	}
}
