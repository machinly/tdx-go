//go:build windows && amd64

package driver

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

const maxCStringBytes = 64 << 20

var (
	kernel32DLL    = syscall.NewLazyDLL("kernel32.dll")
	loadLibraryExW = kernel32DLL.NewProc("LoadLibraryExW")
	cStringLength  = kernel32DLL.NewProc("lstrlenA")
	copyMemory     = kernel32DLL.NewProc("RtlMoveMemory")
)

type nativeDriver struct {
	mu      sync.Mutex
	eventMu sync.RWMutex

	dll                *syscall.DLL
	procs              map[string]*syscall.Proc
	runID              int32
	runMode            int32
	closed             bool
	eventHandler       EventHandler
	callbackPointer    uintptr
	callbackRegistered bool
}

func Open(config Config) (Driver, error) {
	if config.DLLPath == "" || config.RegistrationPath == "" {
		return nil, errors.New("DLL path and registration path are required")
	}
	dllPath, err := filepath.Abs(config.DLLPath)
	if err != nil {
		return nil, fmt.Errorf("resolve DLL path: %w", err)
	}
	if _, err := os.Stat(dllPath); err != nil {
		return nil, fmt.Errorf("stat TPythClient DLL %q: %w", dllPath, err)
	}
	dll, err := loadDLLWithDependencies(dllPath)
	if err != nil {
		return nil, fmt.Errorf("load TPythClient DLL %q: %w", dllPath, err)
	}
	release := true
	defer func() {
		if release {
			_ = dll.Release()
		}
	}()

	procNames := []string{"InitConnect", "CloseConnect", "GetTdxDataStr", "GetProDataInStr", "SetMsgToMain", "TdxFuncMain", "GetOrderStr", "SubscribeGPData", "Register_DataTransferFunc"}
	procs := make(map[string]*syscall.Proc, len(procNames))
	for _, name := range procNames {
		proc, findErr := dll.FindProc(name)
		if findErr != nil {
			return nil, fmt.Errorf("find %s export: %w", name, findErr)
		}
		procs[name] = proc
	}
	identity, err := syscall.ByteSliceFromString(config.RegistrationPath)
	if err != nil {
		return nil, fmt.Errorf("encode registration path: %w", err)
	}
	dllPathBytes, err := syscall.ByteSliceFromString(dllPath)
	if err != nil {
		return nil, fmt.Errorf("encode DLL path: %w", err)
	}
	pointer, _, callErr := procs["InitConnect"].Call(
		uintptr(unsafe.Pointer(&identity[0])),
		uintptr(unsafe.Pointer(&dllPathBytes[0])),
		int32Argument(config.RunMode),
		int32Argument(config.ABIPythonVersion),
		0,
	)
	runtime.KeepAlive(identity)
	runtime.KeepAlive(dllPathBytes)
	if pointer == 0 {
		return nil, callError("InitConnect returned a null pointer", callErr)
	}
	response, err := copyCString(pointer)
	if err != nil {
		return nil, fmt.Errorf("read InitConnect response: %w", err)
	}
	runID, err := initRunID(response)
	if err != nil {
		return nil, err
	}
	release = false
	return &nativeDriver{dll: dll, procs: procs, runID: runID, runMode: config.RunMode}, nil
}

func (driver *nativeDriver) RunID() int32 {
	driver.mu.Lock()
	defer driver.mu.Unlock()
	return driver.runID
}

func (driver *nativeDriver) SetEventHandler(handler EventHandler) {
	driver.eventMu.Lock()
	driver.eventHandler = handler
	driver.eventMu.Unlock()
}

func (driver *nativeDriver) Invoke(export string, payload json.RawMessage, timeoutMS uint32) (json.RawMessage, error) {
	if timeoutMS == 0 {
		return nil, errors.New("timeout must be at least 1ms")
	}
	driver.mu.Lock()
	defer driver.mu.Unlock()
	if driver.closed || driver.runID < 0 {
		return nil, errors.New("TDX driver is closed")
	}
	if export == "SubscribeGPData" {
		return driver.subscribeQuoteLocked(payload, timeoutMS)
	}
	if export == "GetTdxDataStr" && isRealtimeSubscribe(payload) {
		if err := driver.registerCallbackLocked(); err != nil {
			return nil, err
		}
	}
	proc := driver.procs[export]
	if proc == nil || export == "InitConnect" || export == "CloseConnect" || export == "Register_DataTransferFunc" {
		return nil, fmt.Errorf("unsupported callable export %q", export)
	}
	request, err := withRunID(payload, driver.runID)
	if err != nil {
		return nil, err
	}
	return invokeAllPages(export, request, driver.runID, func(page json.RawMessage) (json.RawMessage, error) {
		return driver.callJSONLocked(proc, export, page, timeoutMS)
	})
}

func isRealtimeSubscribe(payload json.RawMessage) bool {
	var request struct {
		Type    int `json:"type"`
		SubType int `json:"sub_type"`
	}
	return json.Unmarshal(payload, &request) == nil && request.Type == 102 && request.SubType == 0
}

func (driver *nativeDriver) callJSONLocked(proc *syscall.Proc, export string, payload json.RawMessage, timeoutMS uint32) (json.RawMessage, error) {
	request, err := syscall.ByteSliceFromString(string(payload))
	if err != nil {
		return nil, fmt.Errorf("encode %s request: %w", export, err)
	}
	pointer, _, callErr := proc.Call(
		int32Argument(driver.runID),
		uintptr(unsafe.Pointer(&request[0])),
		uintptr(timeoutMS),
	)
	runtime.KeepAlive(request)
	if pointer == 0 {
		return nil, callError(export+" returned a null pointer", callErr)
	}
	response, err := copyCString(pointer)
	if err != nil {
		return nil, fmt.Errorf("read %s response: %w", export, err)
	}
	if len(response) == 0 {
		return nil, fmt.Errorf("%s returned an empty string", export)
	}
	return json.RawMessage(response), nil
}

func (driver *nativeDriver) subscribeQuoteLocked(payload json.RawMessage, timeoutMS uint32) (json.RawMessage, error) {
	var request struct {
		StockCode    string `json:"stock_code"`
		StartTime    string `json:"start_time"`
		EndTime      string `json:"end_time"`
		Period       string `json:"period"`
		DividendType int32  `json:"dividend_type"`
		Count        int32  `json:"count"`
	}
	if err := json.Unmarshal(payload, &request); err != nil {
		return nil, fmt.Errorf("decode SubscribeGPData request: %w", err)
	}
	if err := driver.registerCallbackLocked(); err != nil {
		return nil, err
	}
	stockCode, err := syscall.ByteSliceFromString(request.StockCode)
	if err != nil {
		return nil, err
	}
	startTime, err := syscall.ByteSliceFromString(request.StartTime)
	if err != nil {
		return nil, err
	}
	endTime, err := syscall.ByteSliceFromString(request.EndTime)
	if err != nil {
		return nil, err
	}
	period, err := syscall.ByteSliceFromString(request.Period)
	if err != nil {
		return nil, err
	}
	pointer, _, callErr := driver.procs["SubscribeGPData"].Call(
		int32Argument(driver.runID),
		uintptr(unsafe.Pointer(&stockCode[0])),
		uintptr(unsafe.Pointer(&startTime[0])),
		uintptr(unsafe.Pointer(&endTime[0])),
		uintptr(unsafe.Pointer(&period[0])),
		int32Argument(request.DividendType),
		int32Argument(request.Count),
		uintptr(timeoutMS),
	)
	runtime.KeepAlive(stockCode)
	runtime.KeepAlive(startTime)
	runtime.KeepAlive(endTime)
	runtime.KeepAlive(period)
	if pointer == 0 {
		return nil, callError("SubscribeGPData returned a null pointer", callErr)
	}
	response, err := copyCString(pointer)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(response), nil
}

func (driver *nativeDriver) registerCallbackLocked() error {
	if driver.callbackRegistered {
		return nil
	}
	driver.callbackPointer = syscall.NewCallback(func(pointer uintptr) uintptr {
		payload, err := copyCString(pointer)
		if err == nil && len(payload) > 0 {
			driver.eventMu.RLock()
			handler := driver.eventHandler
			driver.eventMu.RUnlock()
			if handler != nil {
				handler(json.RawMessage(payload))
			}
		}
		return 0
	})
	driver.procs["Register_DataTransferFunc"].Call(int32Argument(driver.runID), driver.callbackPointer)
	driver.callbackRegistered = true
	return nil
}

func (driver *nativeDriver) Close() error {
	driver.mu.Lock()
	defer driver.mu.Unlock()
	if driver.closed {
		return nil
	}
	driver.closed = true
	if driver.procs["CloseConnect"] != nil && driver.runID >= 0 {
		driver.procs["CloseConnect"].Call(int32Argument(driver.runID), int32Argument(driver.runMode))
	}
	driver.runID = -1
	if driver.dll != nil {
		if err := driver.dll.Release(); err != nil {
			return fmt.Errorf("unload TPythClient DLL: %w", err)
		}
	}
	return nil
}

func int32Argument(value int32) uintptr { return uintptr(uint32(value)) }

func loadDLLWithDependencies(path string) (*syscall.DLL, error) {
	const loadLibrarySearchDLLLoadDir = 0x00000100
	const loadLibrarySearchDefaultDir = 0x00001000
	pathPointer, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, _, callErr := loadLibraryExW.Call(uintptr(unsafe.Pointer(pathPointer)), 0, loadLibrarySearchDLLLoadDir|loadLibrarySearchDefaultDir)
	runtime.KeepAlive(pathPointer)
	if handle == 0 {
		return nil, callError("LoadLibraryExW returned a null handle", callErr)
	}
	return &syscall.DLL{Name: path, Handle: syscall.Handle(handle)}, nil
}

func copyCString(pointer uintptr) ([]byte, error) {
	if pointer == 0 {
		return nil, errors.New("null C string")
	}
	length, _, _ := cStringLength.Call(pointer)
	if length > maxCStringBytes {
		return nil, fmt.Errorf("C string exceeds %d bytes", maxCStringBytes)
	}
	if length == 0 {
		return []byte{}, nil
	}
	if length > math.MaxInt32 {
		return nil, errors.New("C string is too large")
	}
	result := make([]byte, length)
	copyMemory.Call(uintptr(unsafe.Pointer(&result[0])), pointer, length)
	runtime.KeepAlive(result)
	return result, nil
}

func callError(message string, callErr error) error {
	if errno, ok := callErr.(syscall.Errno); ok && errno == 0 {
		return errors.New(message)
	}
	if callErr == nil {
		return errors.New(message)
	}
	return fmt.Errorf("%s: %w", message, callErr)
}
