// Package logfile opens session logs, including zstd-compressed ones.
package logfile

import (
	"io"
	"os"
	"strings"

	"github.com/klauspost/compress/zstd"
)

// Compressed is the suffix of a zstd-compressed log, such as a Codex
// rollout-<timestamp>-<id>.jsonl.zst.
const Compressed = ".zst"

// Open returns the content of the log at path, decompressed when the path
// ends in Compressed. A corrupt compressed log fails on read.
func Open(path string) (io.ReadCloser, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if !strings.HasSuffix(path, Compressed) {
		return f, nil
	}
	dec, err := zstd.NewReader(f, zstd.WithDecoderConcurrency(1))
	if err != nil {
		f.Close()
		return nil, err
	}
	return &decoded{dec, f}, nil
}

type decoded struct {
	*zstd.Decoder
	file *os.File
}

func (d *decoded) Close() error {
	d.Decoder.Close()
	return d.file.Close()
}
