package tdx

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync/atomic"
)

type OrderType int

const (
	StockBuy             OrderType = 0
	StockSell            OrderType = 1
	CreditBuy            OrderType = 0
	CreditSell           OrderType = 1
	CreditFinanceBuy     OrderType = 69
	CreditSecuritiesSell OrderType = 70
	CreditCoverBuy       OrderType = 71
	CreditStockRepay     OrderType = 76
	ETFPurchase          OrderType = 45
	ETFRedemption        OrderType = 46
	FutureOpenLong       OrderType = 101
	FutureOpenShort      OrderType = 102
	FutureCloseLong      OrderType = 103
	FutureCloseShort     OrderType = 104
	OptionOpenLong       OrderType = 201
	OptionOpenShort      OrderType = 202
	OptionCloseLong      OrderType = 203
	OptionCloseShort     OrderType = 204
)

type PriceType int

const (
	PriceMy         PriceType = 0
	PriceMarket     PriceType = 1
	PriceUpperLimit PriceType = 2
	PriceLowerLimit PriceType = 3
)

type OrderStatus int

const (
	OrderStatusNull          OrderStatus = 0
	OrderStatusUnfilled      OrderStatus = 1
	OrderStatusPartFilled    OrderStatus = 2
	OrderStatusFilled        OrderStatus = 3
	OrderStatusPartCancelled OrderStatus = 4
	OrderStatusCancelled     OrderStatus = 5
)

type Account struct {
	client      *Client
	session     *Session
	id          int64
	name        string
	accountType string
	closed      atomic.Bool
}

func (client *Client) OpenStockAccount(ctx context.Context, account, accountType string) (*Account, error) {
	descriptor, _ := Capability(CapabilityStockAccount)
	if err := client.checkSafety(descriptor, account); err != nil {
		return nil, err
	}
	if accountType == "" {
		accountType = "stock"
	}
	session, err := client.NewSession(ctx)
	if err != nil {
		return nil, err
	}
	response, err := session.invoke(ctx, CapabilityStockAccount, map[string]any{"type": 0, "account": account, "account_type": accountType})
	if err != nil {
		_ = session.Close()
		return nil, err
	}
	value, err := responseScalar(response.Value)
	if err != nil {
		_ = session.Close()
		return nil, fmt.Errorf("decode stock account handle: %w", err)
	}
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id < 0 {
		_ = session.Close()
		return nil, fmt.Errorf("invalid stock account handle %q", value)
	}
	return &Account{client: client, session: session, id: id, name: account, accountType: accountType}, nil
}

func (account *Account) ID() int64 {
	if account == nil {
		return -1
	}
	return account.id
}
func (account *Account) Close() error {
	if account == nil || !account.closed.CompareAndSwap(false, true) {
		return nil
	}
	return account.session.Close()
}

func (account *Account) ensureOpen() error {
	if account == nil || account.session == nil || account.closed.Load() {
		return ErrSessionReleased
	}
	return nil
}

func (account *Account) Asset(ctx context.Context) (Response, error) {
	if err := account.ensureOpen(); err != nil {
		return Response{}, err
	}
	return account.session.invoke(ctx, CapabilityStockAsset, map[string]any{"type": 1, "account_id": account.id})
}

func (account *Account) Orders(ctx context.Context, instrument Instrument, cancelableOnly bool) (RawValue, error) {
	if err := account.ensureOpen(); err != nil {
		return nil, err
	}
	response, err := account.session.invoke(ctx, CapabilityStockOrders, map[string]any{
		"type": 2, "account_id": account.id, "stock_code": string(instrument), "cancelable_only": cancelableOnly,
	})
	if err != nil {
		return nil, err
	}
	return valueRaw(response), nil
}

func (account *Account) Positions(ctx context.Context) (RawValue, error) {
	if err := account.ensureOpen(); err != nil {
		return nil, err
	}
	response, err := account.session.invoke(ctx, CapabilityStockPositions, map[string]any{"type": 3, "account_id": account.id})
	if err != nil {
		return nil, err
	}
	return valueRaw(response), nil
}

type PlaceOrderRequest struct {
	Instrument Instrument
	Type       OrderType
	Volume     int
	PriceType  PriceType
	Price      float64
	Notify     int
}

func (account *Account) PlaceOrder(ctx context.Context, request PlaceOrderRequest) (Response, error) {
	if err := account.ensureOpen(); err != nil {
		return Response{}, err
	}
	if err := validateNonEmpty("instrument", string(request.Instrument)); err != nil {
		return Response{}, err
	}
	if request.Volume <= 0 {
		return Response{}, &ValidationError{Field: "volume", Message: "must be greater than zero"}
	}
	descriptor, _ := Capability(CapabilityOrderStock)
	if err := account.client.checkSafety(descriptor, account.name); err != nil {
		return Response{}, err
	}
	return account.session.invoke(ctx, CapabilityOrderStock, map[string]any{
		"type": 4, "account_id": account.id, "stock_code": string(request.Instrument),
		"order_type": int(request.Type), "order_volume": request.Volume,
		"price_type": int(request.PriceType), "price": request.Price, "notify": request.Notify,
	})
}

func (account *Account) CancelOrder(ctx context.Context, instrument Instrument, orderID string) (Response, error) {
	if err := account.ensureOpen(); err != nil {
		return Response{}, err
	}
	if err := validateNonEmpty("orderID", orderID); err != nil {
		return Response{}, err
	}
	descriptor, _ := Capability(CapabilityCancelStockOrder)
	if err := account.client.checkSafety(descriptor, account.name); err != nil {
		return Response{}, err
	}
	return account.session.invoke(ctx, CapabilityCancelStockOrder, map[string]any{
		"type": 5, "account_id": account.id, "stock_code": string(instrument), "order_id": orderID,
	})
}

// RedactedAccountJSON intentionally omits account identifiers and values. It
// is suitable for diagnostic logs and tests that must not persist account data.
func RedactedAccountJSON(response Response) json.RawMessage {
	return json.RawMessage(`{"redacted":true}`)
}
