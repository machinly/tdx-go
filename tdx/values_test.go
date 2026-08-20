package tdx

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

func TestDecimalPreservesSupplierText(t *testing.T) {
	t.Parallel()
	for _, input := range []string{`"1234567890.123456789"`, `123.4500`, `"--"`, `null`} {
		var value Decimal
		if err := json.Unmarshal([]byte(input), &value); err != nil {
			t.Fatal(err)
		}
		if input == `"--"` && value.Valid {
			t.Fatal("supplier sentinel is valid")
		}
	}
	precise := NewDecimal("1234567890.123456789")
	encoded, _ := json.Marshal(precise)
	if string(encoded) != `"1234567890.123456789"` {
		t.Fatalf("precision changed: %s", encoded)
	}
}

func TestNormalizeSeriesSortsAndFillsBothDirections(t *testing.T) {
	t.Parallel()
	later := time.Date(2026, 8, 20, 0, 0, 0, 0, time.UTC)
	earlier := later.AddDate(0, 0, -1)
	result, err := NormalizeSeries(map[string]SeriesTable{"Close": {Dates: []time.Time{later, earlier}, Columns: []string{"A", "B"}, Values: [][]Decimal{{NewDecimal("2"), {}}, {{}, NewDecimal("3")}}}}, "Close", []string{"X", "Y"})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Dates[0].Equal(earlier) || result.Values[0][0].Raw != "2" || result.Values[1][1].Raw != "3" {
		t.Fatalf("normalized=%#v", result)
	}
	if result.Columns[0] != "X" {
		t.Fatalf("columns=%v", result.Columns)
	}
}

func TestSelectFieldsAndRawValue(t *testing.T) {
	t.Parallel()
	record := Record{"Close": json.RawMessage(`"1.20"`), "Name": json.RawMessage(`"x"`)}
	selected := SelectFields(record, []string{" close ", "missing"})
	if len(selected) != 1 || selected["Close"] == nil {
		t.Fatalf("selected=%v", selected)
	}
	decoded, err := DecodeValue[map[string]string](RawValue(`{"x":"1"}`))
	if err != nil || decoded["x"] != "1" {
		t.Fatalf("decoded=%v,%v", decoded, err)
	}
}

func TestExportTablesWritesTDXLayoutInTempRoot(t *testing.T) {
	backend := &fakeBackend{responder: func(_ context.Context, inv nativeInvocation) (json.RawMessage, error) { return successResponse(inv) }}
	config := testConfig()
	client := newClientWithBackend(config, backend)
	runAt := time.Date(2026, 8, 20, 12, 34, 56, 0, time.Local)
	root := t.TempDir()
	files, err := client.ExportTables(context.Background(), ExportTablesRequest{RootDir: root, Tables: []ExportTable{{Columns: []string{"Date", "收益"}, Rows: [][]any{{runAt, 1.25}}}}, SPName: "probe", XMLFilename: "probe.xml", JSONFilenames: []string{"probe.jsn"}, TableNames: []string{"回测结果"}, RunAt: runAt})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range append([]string{files.XML, files.SP}, files.JSON...) {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("missing %s: %v", path, err)
		}
	}
	jsonPayload, err := os.ReadFile(files.JSON[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(jsonPayload), `"code_g1_t1_1"`) {
		t.Fatalf("JSON=%s", jsonPayload)
	}
	xmlGBK, err := os.ReadFile(files.XML)
	if err != nil {
		t.Fatal(err)
	}
	xmlUTF8, _, err := transform.Bytes(simplifiedchinese.GBK.NewDecoder(), xmlGBK)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(xmlUTF8), "回测结果") || !strings.Contains(string(xmlUTF8), "2026-08-20 12:34:56") {
		t.Fatalf("XML=%s", xmlUTF8)
	}
	parseableXML := strings.Replace(string(xmlUTF8), `encoding="gbk"`, `encoding="UTF-8"`, 1)
	var document struct{}
	if err := xml.Unmarshal([]byte(parseableXML), &document); err != nil {
		t.Fatalf("generated XML is invalid: %v\n%s", err, xmlUTF8)
	}
	if filepath.Dir(files.XML) != filepath.Join(root, "T0002", "cloud_cfg") {
		t.Fatalf("XML path=%s", files.XML)
	}
}

func TestSafetyPolicyDeniesEffectsBeforeBackend(t *testing.T) {
	backend := &fakeBackend{responder: func(_ context.Context, inv nativeInvocation) (json.RawMessage, error) { return successResponse(inv) }}
	config := DefaultConfig()
	client := newClientWithBackend(config, backend)
	if _, err := client.SendMessage(context.Background(), "blocked"); !errors.Is(err, ErrCapabilityDisabled) {
		t.Fatalf("client write=%v", err)
	}
	if _, err := client.SendSource(context.Background(), "x", 0); !errors.Is(err, ErrCapabilityDisabled) {
		t.Fatalf("source=%v", err)
	}
	if _, err := client.OpenStockAccount(context.Background(), "account", "stock"); !errors.Is(err, ErrCapabilityDisabled) {
		t.Fatalf("account=%v", err)
	}
	if len(backend.calls) != 0 {
		t.Fatalf("disabled calls reached backend: %v", backend.calls)
	}
}

func TestAllowedAccountAndTradingAreIndependentGates(t *testing.T) {
	backend := &fakeBackend{responder: func(_ context.Context, inv nativeInvocation) (json.RawMessage, error) { return successResponse(inv) }}
	config := DefaultConfig()
	config.Safety.AllowAccountRead = true
	config.Safety.AllowedAccounts = []string{"allowed"}
	client := newClientWithBackend(config, backend)
	if _, err := client.OpenStockAccount(context.Background(), "denied", "stock"); !errors.Is(err, ErrCapabilityDisabled) {
		t.Fatalf("allowlist=%v", err)
	}
	account, err := client.OpenStockAccount(context.Background(), "allowed", "stock")
	if err != nil {
		t.Fatal(err)
	}
	defer account.Close()
	_, err = account.PlaceOrder(context.Background(), PlaceOrderRequest{Instrument: "600519.SH", Volume: 100})
	if !errors.Is(err, ErrCapabilityDisabled) {
		t.Fatalf("trading gate=%v", err)
	}
}

func TestSubscriptionCallbackCanCloseSubscription(t *testing.T) {
	backend := &fakeBackend{responder: func(_ context.Context, inv nativeInvocation) (json.RawMessage, error) { return successResponse(inv) }}
	client := newClientWithBackend(testConfig(), backend)
	lease, err := backend.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	session := &Session{client: client, lease: lease}
	closed := make(chan error, 1)
	var subscription *Subscription
	subscription = newSubscription(session, subscriptionRealtime, []Instrument{"600519.SH"}, func(QuoteEvent) { closed <- subscription.Close(context.Background()) })
	lease.(*fakeLease).events <- json.RawMessage(`{"ErrorId":"0","Code":"600519.SH"}`)
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("callback close deadlocked")
	}
}

func TestSubscriptionReportsPinnedWorkerLossAndReleasesLease(t *testing.T) {
	backend := &fakeBackend{responder: func(_ context.Context, invocation nativeInvocation) (json.RawMessage, error) {
		return successResponse(invocation)
	}}
	client := newClientWithBackend(testConfig(), backend)
	leaseValue, err := backend.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	lease := leaseValue.(*fakeLease)
	session := &Session{client: client, lease: lease}
	subscription := newSubscription(session, subscriptionRealtime, []Instrument{"600519.SH"}, func(QuoteEvent) {})
	close(lease.done)
	select {
	case <-subscription.Done():
	case <-time.After(time.Second):
		t.Fatal("subscription did not finish after worker loss")
	}
	if !errors.Is(subscription.Err(), ErrWorkerLost) {
		t.Fatalf("subscription error = %v", subscription.Err())
	}
	if !lease.released.Load() {
		t.Fatal("lost subscription did not release its lease")
	}
	if err := subscription.Close(context.Background()); !errors.Is(err, ErrWorkerLost) {
		t.Fatalf("Close error = %v", err)
	}
}

func TestParseResponseHandlesNumericErrorIDAndRejectsMalformedResponse(t *testing.T) {
	t.Parallel()
	response, err := parseResponse(CapabilityStockInfo, json.RawMessage(`{"ErrorId":0,"Value":{}}`))
	if err != nil || response.ErrorID != "0" {
		t.Fatalf("response=%#v,%v", response, err)
	}
	if _, err := parseResponse(CapabilityStockInfo, json.RawMessage(`{"Value":{}}`)); !errors.Is(err, ErrProtocol) {
		t.Fatalf("missing ErrorId=%v", err)
	}
}
