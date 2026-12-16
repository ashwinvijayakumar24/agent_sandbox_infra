package main

import (
	"bufio"
	"compress/gzip"
	"io"
	"os"
	"strings"
)

// split writes each line of a JSONL trace file as its own gzipped file, so
// a pod reads one episode instead of the whole set.
func split(src, dir string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	var r io.Reader = f
	if strings.HasSuffix(src, ".gz") {
		if r, err = gzip.NewReader(f); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	br := bufio.NewReaderSize(r, 1<<20)
	for i := 0; ; {
		line, err := br.ReadBytes('\n')
		if len(strings.TrimSpace(string(line))) > 0 {
			if werr := writeGz(episodeFile(dir, i), line); werr != nil {
				return werr
			}
			i++
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func writeGz(path string, b []byte) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	z := gzip.NewWriter(f)
	_, werr := z.Write(b)
	if err := z.Close(); werr == nil {
		werr = err
	}
	if err := f.Close(); werr == nil {
		werr = err
	}
	return werr
}
