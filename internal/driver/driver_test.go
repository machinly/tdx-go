package driver

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestInitRunIDAcceptsFreshAndReconnect(t *testing.T) {
	t.Parallel()
	for _, input := range []string{`{"ErrorId":"0","run_id":"17"}`, `{"ErrorId":12,"run_id":18}`} {
		runID, err := initRunID([]byte(input))
		if err != nil || runID < 17 {
			t.Fatalf("initRunID(%s) = %d, %v", input, runID, err)
		}
	}
	if _, err := initRunID([]byte(`{"ErrorId":"5","Error":"no"}`)); err == nil {
		t.Fatal("expected supplier init error")
	}
}

func TestInvokeAllPagesJoinsTransportPages(t *testing.T) {
	t.Parallel()
	calls := 0
	call := func(payload json.RawMessage) (json.RawMessage, error) {
		calls++
		if calls == 1 {
			return json.RawMessage(`{"TPythPaged":true,"page_token":"a","total_pages":2,"page_data":"{\"ErrorId\":\"0\",\"Value\":"}`), nil
		}
		if !strings.Contains(string(payload), `"_tpyth_page_index":1`) {
			t.Fatalf("second request = %s", payload)
		}
		return json.RawMessage(`{"TPythPaged":true,"page_data":"[1,2]}"}`), nil
	}
	got, err := invokeAllPages("GetTdxDataStr", json.RawMessage(`{"id":1,"type":2}`), 1, call)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"ErrorId":"0","Value":[1,2]}` {
		t.Fatalf("got %s", got)
	}
}

func TestBatchFormulaPreservesNativeOrder(t *testing.T) {
	for _, paged := range []bool{false, true} {
		want := `{"ErrorId":"19","600519.SH":{"A":1},"000001.SZ":{"A":2}}`
		i := 0
		got, e := invokeAllPages("TdxFuncMain", json.RawMessage(`{"id":7,"type":4}`), 7, func(p json.RawMessage) (json.RawMessage, error) {
			if !paged {
				return []byte(want), nil
			}
			chunk := []string{want[:16], want[16:]}[i]
			i++
			return json.Marshal(map[string]any{"TPythPaged": true, "page_token": "test", "total_pages": 2, "page_data": chunk})
		})
		if e != nil || string(got) != want {
			t.Fatal(e, string(got))
		}
	}
}

func TestInvokeAllPagesMergesKlineStockCursor(t *testing.T) {
	t.Parallel()
	call := func(payload json.RawMessage) (json.RawMessage, error) {
		var request map[string]any
		_ = json.Unmarshal(payload, &request)
		index := int(request["stock_page_index"].(float64))
		if index == 0 {
			return json.RawMessage(`{"ErrorId":"0","KlinePaged":true,"has_more":true,"next_stock_page_index":1,"Value":{"A":{"Date":["1"]}}}`), nil
		}
		if index == 1 {
			return json.RawMessage(`{"ErrorId":"0","KlinePaged":true,"has_more":false,"next_stock_page_index":2,"Value":{"B":{"Date":["2"]}}}`), nil
		}
		return nil, fmt.Errorf("bad index %d", index)
	}
	got, err := invokeAllPages("GetTdxDataStr", json.RawMessage(`{"id":1,"type":1}`), 1, call)
	if err != nil {
		t.Fatal(err)
	}
	var object map[string]any
	if err := json.Unmarshal(got, &object); err != nil {
		t.Fatal(err)
	}
	value := object["Value"].(map[string]any)
	if len(value) != 2 || object["has_more"] != false {
		t.Fatalf("merged = %s", got)
	}
}

func TestWithRunIDRejectsInvalidJSON(t *testing.T) {
	t.Parallel()
	if _, err := withRunID(json.RawMessage(`null`), 1); err == nil {
		t.Fatal("expected object validation error")
	}
}
