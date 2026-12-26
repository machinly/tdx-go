// Package driver is the only package that knows the TPythClient DLL ABI.
package driver

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
)

var ErrUnsupported = errors.New("TPythClient.dll requires Windows amd64")

type Config struct {
	DLLPath          string
	RegistrationPath string
	RunMode          int32
	ABIPythonVersion int32
}

type EventHandler func(json.RawMessage)

type Driver interface {
	RunID() int32
	Invoke(export string, payload json.RawMessage, timeoutMS uint32) (json.RawMessage, error)
	SetEventHandler(EventHandler)
	Close() error
}

type OpenFunc func(Config) (Driver, error)

func scalarString(raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", errors.New("empty scalar")
	}
	if trimmed[0] == '"' {
		var value string
		if err := json.Unmarshal(trimmed, &value); err != nil {
			return "", err
		}
		return value, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return "", err
	}
	switch value := value.(type) {
	case json.Number:
		return value.String(), nil
	case bool:
		return strconv.FormatBool(value), nil
	default:
		return "", fmt.Errorf("unsupported scalar %T", value)
	}
}

func initRunID(response []byte) (int32, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(response, &object); err != nil {
		return -1, fmt.Errorf("decode InitConnect response: %w", err)
	}
	errorID, err := scalarString(object["ErrorId"])
	if err != nil {
		return -1, fmt.Errorf("decode InitConnect ErrorId: %w", err)
	}
	if errorID != "0" && errorID != "12" {
		message, _ := scalarString(object["Error"])
		return -1, fmt.Errorf("InitConnect ErrorId=%s: %s", errorID, message)
	}
	runIDText, err := scalarString(object["run_id"])
	if err != nil {
		return -1, fmt.Errorf("decode InitConnect run_id: %w", err)
	}
	runID, err := strconv.ParseInt(runIDText, 10, 32)
	if err != nil || runID < 0 {
		return -1, fmt.Errorf("invalid InitConnect run_id %q", runIDText)
	}
	return int32(runID), nil
}

func withRunID(payload json.RawMessage, runID int32) (json.RawMessage, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(payload, &object); err != nil {
		return nil, fmt.Errorf("decode invocation payload: %w", err)
	}
	if object == nil {
		return nil, errors.New("invocation payload must be a JSON object")
	}
	encoded, _ := json.Marshal(runID)
	object["id"] = encoded
	result, err := json.Marshal(object)
	if err != nil {
		return nil, fmt.Errorf("encode invocation payload: %w", err)
	}
	return result, nil
}

type callOnceFunc func(json.RawMessage) (json.RawMessage, error)

// invokeAllPages reproduces tqcenter's transport-level paging, followed by
// the stock cursor used for K-line calls and the stock pages used by
// professional-data calls. Every page stays in the same worker connection.
func invokeAllPages(export string, request json.RawMessage, runID int32, callOnce callOnceFunc) (json.RawMessage, error) {
	requestObject, err := decodeObject(request)
	if err != nil {
		return nil, err
	}
	// Formula selection order is significant. Keep the validated native
	// document, including across transport pages, before map re-encoding.
	orderedFormula := export == "TdxFuncMain" && intNumber(requestObject["type"], -1) == 4
	var formulaBody json.RawMessage
	callRPC := func(object map[string]any) (map[string]any, error) {
		payload, err := json.Marshal(object)
		if err != nil {
			return nil, err
		}
		first, err := callOnce(payload)
		if err != nil {
			return nil, err
		}
		firstObject, err := decodeObject(first)
		if err != nil {
			return nil, err
		}
		paged, _ := firstObject["TPythPaged"].(bool)
		if !paged {
			if orderedFormula {
				formulaBody = first
			}
			return firstObject, nil
		}
		token, _ := firstObject["page_token"].(string)
		totalPages := intNumber(firstObject["total_pages"], 1)
		chunks := []string{stringNumber(firstObject["page_data"])}
		for pageIndex := 1; pageIndex < totalPages; pageIndex++ {
			pagePayload, _ := json.Marshal(map[string]any{
				"id":                runID,
				"_tpyth_page_token": token,
				"_tpyth_page_index": pageIndex,
			})
			page, err := callOnce(pagePayload)
			if err != nil {
				return nil, fmt.Errorf("read transport page %d: %w", pageIndex, err)
			}
			pageObject, err := decodeObject(page)
			if err != nil {
				return nil, fmt.Errorf("decode transport page %d: %w", pageIndex, err)
			}
			isPaged, _ := pageObject["TPythPaged"].(bool)
			if !isPaged {
				return nil, fmt.Errorf("transport page %d is not marked TPythPaged", pageIndex)
			}
			chunks = append(chunks, stringNumber(pageObject["page_data"]))
		}
		body := []byte(joinStrings(chunks))
		if orderedFormula {
			formulaBody = body
		}
		return decodeObject(body)
	}

	if export == "GetTdxDataStr" && intNumber(requestObject["type"], -1) == 1 {
		requestObject["stock_page_index"] = 0
		if _, exists := requestObject["stock_page_size"]; !exists {
			requestObject["stock_page_size"] = 100
		}
		first, err := callRPC(cloneObject(requestObject))
		if err != nil {
			return nil, err
		}
		klinePaged, _ := first["KlinePaged"].(bool)
		if !klinePaged {
			return json.Marshal(first)
		}
		result := cloneObject(first)
		values := map[string]any{}
		errorsByStock := map[string]any{}
		delete(result, "KlineTotal")
		current := 0
		page := first
		for {
			mergeMap(values, objectValue(page["Value"]))
			mergeMap(errorsByStock, objectValue(page["Errors"]))
			hasMore, _ := page["has_more"].(bool)
			next := intNumber(page["next_stock_page_index"], 0)
			if !hasMore {
				result["next_stock_page_index"] = next
				break
			}
			if next <= current {
				return nil, errors.New("K-line stock cursor did not advance")
			}
			pageRequest := cloneObject(requestObject)
			pageRequest["stock_page_index"] = next
			current = next
			page, err = callRPC(pageRequest)
			if err != nil {
				return nil, err
			}
		}
		result["Value"] = values
		if len(errorsByStock) > 0 {
			result["Errors"] = errorsByStock
		}
		result["has_more"] = false
		return json.Marshal(result)
	}

	if export == "GetProDataInStr" {
		if _, exists := requestObject["stock_page_index"]; !exists {
			requestObject["stock_page_index"] = 0
		}
		first, err := callRPC(cloneObject(requestObject))
		if err != nil {
			return nil, err
		}
		proPaged, _ := first["ProDataPaged"].(bool)
		if !proPaged {
			return json.Marshal(first)
		}
		result := cloneObject(first)
		values := map[string]any{}
		errorsByStock := map[string]any{}
		totalPages := intNumber(first["stock_total_pages"], 1)
		for pageIndex := 0; pageIndex < totalPages; pageIndex++ {
			page := first
			if pageIndex > 0 {
				pageRequest := cloneObject(requestObject)
				pageRequest["stock_page_index"] = pageIndex
				page, err = callRPC(pageRequest)
				if err != nil {
					return nil, err
				}
			}
			mergeMap(values, objectValue(page["Value"]))
			mergeMap(errorsByStock, objectValue(page["Errors"]))
		}
		result["Value"] = values
		if len(errorsByStock) > 0 {
			result["Errors"] = errorsByStock
		}
		return json.Marshal(result)
	}

	response, err := callRPC(requestObject)
	if err != nil {
		return nil, err
	}
	if orderedFormula {
		return formulaBody, nil
	}
	return json.Marshal(response)
}

func decodeObject(payload []byte) (map[string]any, error) {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	var object map[string]any
	if err := decoder.Decode(&object); err != nil {
		return nil, fmt.Errorf("decode supplier JSON: %w", err)
	}
	if object == nil {
		return nil, errors.New("supplier JSON is not an object")
	}
	return object, nil
}

func cloneObject(source map[string]any) map[string]any {
	clone := make(map[string]any, len(source))
	for key, value := range source {
		clone[key] = value
	}
	return clone
}

func objectValue(value any) map[string]any {
	object, _ := value.(map[string]any)
	return object
}

func mergeMap(target, source map[string]any) {
	for key, value := range source {
		target[key] = value
	}
}

func intNumber(value any, fallback int) int {
	switch value := value.(type) {
	case json.Number:
		parsed, err := strconv.Atoi(value.String())
		if err == nil {
			return parsed
		}
	case float64:
		return int(value)
	case int:
		return value
	case string:
		parsed, err := strconv.Atoi(value)
		if err == nil {
			return parsed
		}
	}
	return fallback
}

func stringNumber(value any) string {
	if value == nil {
		return ""
	}
	if text, ok := value.(string); ok {
		return text
	}
	return fmt.Sprint(value)
}

func joinStrings(values []string) string {
	var buffer bytes.Buffer
	for _, value := range values {
		buffer.WriteString(value)
	}
	return buffer.String()
}
