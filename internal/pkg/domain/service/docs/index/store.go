package index

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"math"
	"os"
	"path/filepath"
)

// store keeps the vectors of one model in an append-only file: per vector, the 32 bytes of the
// section digest, the length as uint32 and the float32s, little endian. A record cut by a crash
// is dropped when the file is read.
type store struct {
	path string
}

func newStore(folder, model string) store {
	sum := sha256.Sum256([]byte(model))
	return store{path: filepath.Join(folder, "vectors-"+hex.EncodeToString(sum[:8])+".bin")}
}

// load returns the vectors by digest; none when the file does not exist.
func (s store) load() (map[string][]float32, error) {
	known := map[string][]float32{}
	file, err := os.Open(s.path)
	if os.IsNotExist(err) {
		return known, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	reader := bufio.NewReader(file)
	for {
		head := make([]byte, 36)
		if _, err := io.ReadFull(reader, head); err != nil {
			return known, nil
		}
		values := make([]byte, 4*int(binary.LittleEndian.Uint32(head[32:])))
		if _, err := io.ReadFull(reader, values); err != nil {
			return known, nil
		}
		vector := make([]float32, len(values)/4)
		for i := range vector {
			vector[i] = math.Float32frombits(binary.LittleEndian.Uint32(values[4*i:]))
		}
		known[hex.EncodeToString(head[:32])] = vector
	}
}

// add appends the vectors by digest.
func (s store) add(digests []string, vectors [][]float32) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(s.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	var out []byte
	for i, digest := range digests {
		raw, _ := hex.DecodeString(digest)
		out = append(out, raw...)
		out = binary.LittleEndian.AppendUint32(out, uint32(len(vectors[i])))
		for _, value := range vectors[i] {
			out = binary.LittleEndian.AppendUint32(out, math.Float32bits(value))
		}
	}
	_, err = file.Write(out)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}
