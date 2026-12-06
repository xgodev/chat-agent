package onnx

import (
	"fmt"
	"sync"

	"github.com/xgodev/boost/model/errors"
	ort "github.com/yalue/onnxruntime_go"
)

// environment guards the process-wide onnxruntime environment.
var environment sync.Mutex

// Runtime is the Opener on onnxruntime: the model's first two inputs take the ids and the
// attention mask, and its second output is the pooled vector.
func Runtime(library, model string, threads int) (Network, error) {
	environment.Lock()
	defer environment.Unlock()
	if !ort.IsInitialized() {
		ort.SetSharedLibraryPath(library)
		if err := ort.InitializeEnvironment(); err != nil {
			return nil, err
		}
	}
	options, err := ort.NewSessionOptions()
	var inputs, outputs []ort.InputOutputInfo
	if err == nil {
		defer func() { _ = options.Destroy() }()
		err = options.SetIntraOpNumThreads(threads)
	}
	if err == nil {
		err = options.SetInterOpNumThreads(1)
	}
	if err == nil {
		inputs, outputs, err = ort.GetInputOutputInfoWithOptions(model, options)
	}
	if err == nil && (len(inputs) < 2 || len(outputs) < 2) {
		err = errors.NewNotValid(nil, fmt.Sprintf("the model has %d inputs and %d outputs, not 2 and 2", len(inputs), len(outputs)))
	}
	var session *ort.DynamicAdvancedSession
	if err == nil {
		session, err = ort.NewDynamicAdvancedSession(model, []string{inputs[0].Name, inputs[1].Name},
			[]string{outputs[0].Name, outputs[1].Name}, options)
	}
	if err != nil {
		return nil, err
	}
	return network{session}, nil
}

type network struct {
	session *ort.DynamicAdvancedSession
}

// Run returns the pooled vector of ids.
func (n network) Run(ids []int64) ([]float32, error) {
	mask := make([]int64, len(ids))
	for i := range mask {
		mask[i] = 1
	}
	shape := ort.NewShape(1, int64(len(ids)))
	// The tensors only fail on a bad shape or short data, which these cannot have.
	idsTensor, _ := ort.NewTensor(shape, ids)
	defer func() { _ = idsTensor.Destroy() }()
	maskTensor, _ := ort.NewTensor(shape, mask)
	defer func() { _ = maskTensor.Destroy() }()
	outputs := []ort.Value{nil, nil}
	if err := n.session.Run([]ort.Value{idsTensor, maskTensor}, outputs); err != nil {
		return nil, err
	}
	defer func() {
		for _, output := range outputs {
			_ = output.Destroy()
		}
	}()
	pooled, ok := outputs[1].(*ort.Tensor[float32])
	if !ok {
		return nil, errors.NewNotValid(nil, "the pooled output is not float32")
	}
	return append([]float32(nil), pooled.GetData()...), nil
}
