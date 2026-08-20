//go:build windows

package tdx

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func openRealWithSafety(t *testing.T, safety SafetyPolicy) *Client {
	t.Helper()
	config := DefaultConfig()
	config.Safety = safety
	if worker := os.Getenv("TDX_GO_WORKER"); worker != "" {
		config.WorkerPath = worker
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	client, err := Open(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer closeCancel()
		if err := client.Close(closeCtx); err != nil {
			t.Error(err)
		}
	})
	return client
}

// This test is intentionally separate from TDX_GO_INTEGRATION: it creates
// visible diagnostic output and a temporary user sector, then removes it.
func TestRealReversibleClientActions(t *testing.T) {
	if os.Getenv("TDX_GO_REVERSIBLE_INTEGRATION") != "1" {
		t.Skip("set TDX_GO_REVERSIBLE_INTEGRATION=1 to permit reversible client actions")
	}
	client := openRealWithSafety(t, SafetyPolicy{AllowClientWrites: true})
	ctx := context.Background()
	now := time.Now()
	code := fmt.Sprintf("G%04d", now.Unix()%10000)
	sectors, err := client.UserSectors(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(sectors), code) {
		t.Fatalf("temporary sector %s already exists", code)
	}

	created := false
	defer func() {
		if created {
			_, _ = client.ClearSector(context.Background(), code)
			_, _ = client.DeleteSector(context.Background(), code)
		}
	}()
	if _, err := client.CreateSector(ctx, code, "tdx-go probe"); err != nil {
		t.Fatal(err)
	}
	created = true
	if _, err := client.UpdateUserSector(ctx, code, []Instrument{"600519.SH"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := client.RenameSector(ctx, code, "tdx-go probe renamed"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.ClearSector(ctx, code); err != nil {
		t.Fatal(err)
	}
	if _, err := client.DeleteSector(ctx, code); err != nil {
		t.Fatal(err)
	}
	created = false
	afterDelete, err := client.UserSectors(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(afterDelete), code) {
		t.Fatalf("temporary sector %s remains after delete", code)
	}

	marker := "tdx-go reversible probe " + now.Format(time.RFC3339)
	if _, err := client.SendMessage(ctx, marker); err != nil {
		t.Fatal(err)
	}
	readme, err := filepath.Abs(filepath.Join("..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.SendFile(ctx, readme); err != nil {
		t.Fatal(err)
	}
	if _, err := client.SendWarning(ctx, WarningRequest{Instruments: []Instrument{"600519.SH"}, Times: []time.Time{now}, Prices: []string{"0"}, Closes: []string{"0"}, Volumes: []string{"0"}, Reasons: []string{marker}, Count: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.SendBacktestData(ctx, BacktestDataRequest{Instrument: "600519.SH", Times: []time.Time{now}, Data: [][]string{{"0"}}, Count: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.ExecuteTDX(ctx, ""); err != nil {
		t.Fatal(err)
	}
}

// Account integration is opt-in and deliberately asserts only shape. No
// handle, security, amount, position, or order data is printed or persisted.
func TestRealAccountReadsAreRedacted(t *testing.T) {
	if os.Getenv("TDX_GO_ACCOUNT_INTEGRATION") != "1" {
		t.Skip("set TDX_GO_ACCOUNT_INTEGRATION=1 to permit current-account reads")
	}
	client := openRealWithSafety(t, SafetyPolicy{AllowAccountRead: true})
	account, err := client.OpenStockAccount(context.Background(), "", "stock")
	if err != nil {
		t.Fatal(err)
	}
	defer account.Close()
	asset, err := account.Asset(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := account.Orders(context.Background(), "", false); err != nil {
		t.Fatal(err)
	}
	if _, err := account.Positions(context.Background()); err != nil {
		t.Fatal(err)
	}
	if string(RedactedAccountJSON(asset)) != `{"redacted":true}` {
		t.Fatal("account response was not redacted")
	}
}

// No test in this repository ever opts into AllowTrading or AllowSourceSend
// while using the real DLL. Their success contracts use the fake driver; the
// installed runtime is tested only at the policy rejection boundary.
func TestRealTradingAndSourceRemainRejected(t *testing.T) {
	if os.Getenv("TDX_GO_INTEGRATION") != "1" {
		t.Skip("set TDX_GO_INTEGRATION=1 to start read-only workers")
	}
	client := openRealWithSafety(t, SafetyPolicy{})
	if _, err := client.SendSource(context.Background(), "print('must not be sent')", 0); !strings.Contains(fmt.Sprint(err), "disabled") {
		t.Fatalf("source rejection=%v", err)
	}
	descriptor, _ := Capability(CapabilityOrderStock)
	if err := client.checkSafety(descriptor, ""); err == nil {
		t.Fatal("trading unexpectedly enabled")
	}
}

func TestRealNoTemporaryProbeSectorRemains(t *testing.T) {
	if os.Getenv("TDX_GO_INTEGRATION") != "1" {
		t.Skip("set TDX_GO_INTEGRATION=1 to inspect current user sectors")
	}
	client := openRealWithSafety(t, SafetyPolicy{})
	sectors, err := client.UserSectors(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(sectors)), "tdx-go probe") {
		t.Fatal("a temporary tdx-go probe sector remains")
	}
}
