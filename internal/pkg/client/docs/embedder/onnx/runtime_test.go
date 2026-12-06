package onnx

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protowire"
)

// The ONNX element types the test models use.
const (
	float32Type = 1
	int32Type   = 6
	int64Type   = 7
)

type message []byte

func (m message) bytes(field protowire.Number, value []byte) message {
	m = protowire.AppendTag(m, field, protowire.BytesType)
	return protowire.AppendBytes(m, value)
}

func (m message) text(field protowire.Number, value string) message {
	return m.bytes(field, []byte(value))
}

func (m message) number(field protowire.Number, value int64) message {
	m = protowire.AppendTag(m, field, protowire.VarintType)
	return protowire.AppendVarint(m, uint64(value))
}

// tensor is a ValueInfoProto of shape [1, n].
func tensor(name string, kind int64) []byte {
	shape := message(nil).bytes(1, message(nil).number(1, 1)).bytes(1, message(nil).text(2, "n"))
	return message(nil).text(1, name).bytes(2, message(nil).bytes(1, message(nil).number(1, kind).bytes(2, shape)))
}

// node is a NodeProto; cast, when not zero, is the "to" attribute of a Cast.
func node(op, in, out string, cast int64) []byte {
	n := message(nil).text(1, in).text(2, out).text(3, out).text(4, op)
	if cast != 0 {
		n = n.bytes(5, message(nil).text(1, "to").number(3, cast).number(20, 2))
	}
	return n
}

// model writes an ONNX model whose inputs have kind in and whose outputs are what nodes make.
func model(t *testing.T, in int64, inputs []string, outputs map[string]int64, nodes ...[]byte) string {
	graph := message(nil).text(2, "test")
	for _, n := range nodes {
		graph = graph.bytes(1, n)
	}
	for _, name := range inputs {
		graph = graph.bytes(11, tensor(name, in))
	}
	for _, name := range []string{"pooled_0", "pooled_1"} {
		if kind, ok := outputs[name]; ok {
			graph = graph.bytes(12, tensor(name, kind))
		}
	}
	content := message(nil).number(1, 8).bytes(7, graph).bytes(8, message(nil).text(1, "").number(2, 13))
	path := filepath.Join(t.TempDir(), "model.onnx")
	require.NoError(t, os.WriteFile(path, content, 0o644))
	return path
}

// library is the onnxruntime library: ONNXRUNTIME_LIB, else the one the Go binding tests with.
func library(t *testing.T) string {
	if path := os.Getenv("ONNXRUNTIME_LIB"); path != "" {
		return path
	}
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/yalue/onnxruntime_go").Output()
	require.NoError(t, err)
	name := map[string]string{"darwin/arm64": "onnxruntime_arm64.dylib", "linux/arm64": "onnxruntime_arm64.so"}[runtime.GOOS+"/"+runtime.GOARCH]
	require.NotEmpty(t, name, "set ONNXRUNTIME_LIB to the onnxruntime library")
	return filepath.Join(strings.TrimSpace(string(out)), "test_data", name)
}

func TestRuntime(t *testing.T) {
	both := []string{"input_ids", "attention_mask"}
	float := map[string]int64{"pooled_0": float32Type, "pooled_1": float32Type}
	good := model(t, int64Type, both, float,
		node("Cast", "attention_mask", "pooled_0", float32Type), node("Cast", "input_ids", "pooled_1", float32Type))

	_, err := Runtime(filepath.Join(t.TempDir(), "nothing.so"), good, 1)
	require.Error(t, err)

	lib := library(t)
	network, err := Runtime(lib, good, 1)
	require.NoError(t, err)
	vector, err := network.Run([]int64{7, 9})
	require.NoError(t, err)
	assert.Equal(t, []float32{7, 9}, vector)

	_, err = Runtime(lib, filepath.Join(t.TempDir(), "none.onnx"), 1)
	assert.Error(t, err)

	single := model(t, int64Type, both[:1], map[string]int64{"pooled_0": int64Type}, node("Identity", "input_ids", "pooled_0", 0))
	_, err = Runtime(lib, single, 1)
	assert.EqualError(t, err, "the model has 1 inputs and 1 outputs, not 2 and 2")

	narrow := model(t, int32Type, both, float,
		node("Cast", "attention_mask", "pooled_0", float32Type), node("Cast", "input_ids", "pooled_1", float32Type))
	network, err = Runtime(lib, narrow, 1)
	require.NoError(t, err)
	_, err = network.Run([]int64{1})
	assert.Error(t, err)

	whole := model(t, int64Type, both, map[string]int64{"pooled_0": float32Type, "pooled_1": int64Type},
		node("Cast", "attention_mask", "pooled_0", float32Type), node("Identity", "input_ids", "pooled_1", 0))
	network, err = Runtime(lib, whole, 1)
	require.NoError(t, err)
	_, err = network.Run([]int64{1})
	assert.EqualError(t, err, "the pooled output is not float32")
}
