package tdx

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

func TestFormulaBatchRawSupportsFlattenedSupplierShape(t *testing.T) {
	response, err := parseResponse(CapabilityRunIndicatorBatch, json.RawMessage(`{"ErrorId":"0","000001.SZ":{"OUTPUT2":[{"Date":"20260903","Value":"5.30482340"}]},"600519.SH":{"OUTPUT2":[{"Date":"20260903","Value":"19.93892288"}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	value, err := formulaBatchRaw(response)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeValue[map[string]json.RawMessage](value)
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded) != 2 || decoded["000001.SZ"] == nil || decoded["600519.SH"] == nil || decoded["ErrorId"] != nil {
		t.Fatalf("flattened formula result = %s", value)
	}
}

func TestFormulaBatchRawPreservesWrappedShape(t *testing.T) {
	response, err := parseResponse(CapabilityRunIndicatorBatch, json.RawMessage(`{"ErrorId":"0","Value":{"600519.SH":{"OUTPUT2":[]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	value, err := formulaBatchRaw(response)
	if err != nil {
		t.Fatal(err)
	}
	if string(value) != `{"600519.SH":{"OUTPUT2":[]}}` {
		t.Fatalf("wrapped formula result = %s", value)
	}
}

func TestFormulaBatchRawReturnsEmptyObjectForControlOnlyResponse(t *testing.T) {
	response, err := parseResponse(CapabilityRunIndicatorBatch, json.RawMessage(`{"ErrorId":"0","Msg":"ok"}`))
	if err != nil {
		t.Fatal(err)
	}
	value, err := formulaBatchRaw(response)
	if err != nil {
		t.Fatal(err)
	}
	if string(value) != `{}` {
		t.Fatalf("control-only formula result = %s", value)
	}
}

func TestFormulaBatchResponseContract(t *testing.T) {
	const stocks = `{"000001.SZ":{"OUTPUT2":[{"Date":"20260903","Value":"5.30482340"}]},"600519.SH":{"OUTPUT2":[{"Date":"20260903","Value":"19.93892288"}]}}`
	for _, method := range []string{"formula", "indicator", "selector", "expert"} {
		for _, fixture := range []struct {
			name, response, want string
			errorID              string
		}{
			{"flattened", `{"ErrorId":"0","Error":"","Msg":"ok",` + stocks[1:], stocks, ""},
			{"wrapped", `{"ErrorId":0,"Value":` + stocks + `}`, stocks, ""},
			{"null_value", `{"ErrorId":"0","Value":null,` + stocks[1:], stocks, ""},
			{"empty", `{"ErrorId":"0","Value":null,"Msg":"ok","Error":""}`, `{}`, ""},
			{"wrapped_precedence", `{"ErrorId":"0","Value":{},"600519.SH":{}}`, `{}`, ""},
			{"partial_error_19", `{"ErrorId":"19","Msg":"partial",` + stocks[1:], "", "19"},
			{"wrapped_error_19", `{"ErrorId":19,"Value":` + stocks + `}`, "", "19"},
		} {
			t.Run(method+"/"+fixture.name, func(t *testing.T) {
				backend := &fakeBackend{responder: func(context.Context, nativeInvocation) (json.RawMessage, error) {
					return json.RawMessage(fixture.response), nil
				}}
				client := newClientWithBackend(DefaultConfig(), backend)
				call := map[string]func(context.Context, FormulaBatchRequest) (RawValue, error){
					"formula": client.RunFormulaBatch, "indicator": client.RunIndicatorBatch,
					"selector": client.RunSelectorBatch, "expert": client.RunExpertBatch,
				}[method]
				value, err := call(context.Background(), FormulaBatchRequest{
					Name: "MACD", Instruments: []Instrument{"000001.SZ", "600519.SH"}, Period: PeriodDay, Count: 20,
				})
				if fixture.errorID != "" {
					var vendor *VendorError
					if !errors.As(err, &vendor) || vendor.ErrorID != fixture.errorID || value != nil {
						t.Fatalf("value=%s error=%v, want nil value and VendorError %s", value, err, fixture.errorID)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				var got, want any
				if err := json.Unmarshal(value, &got); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal([]byte(fixture.want), &want); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("result=%s, want %s", value, fixture.want)
				}
			})
		}
	}
}
