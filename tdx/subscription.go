package tdx

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

type QuoteEvent struct {
	Instrument Instrument
	ErrorID    string
	Raw        RawValue
}

type QuoteCallback func(QuoteEvent)

type SubscribeQuoteRequest struct {
	Instrument Instrument
	Period     Period
	Start      time.Time
	End        time.Time
	Count      int
	Adjustment Adjustment
}

type subscriptionKind uint8

const (
	subscriptionRealtime subscriptionKind = iota
	subscriptionQuote
)

type Subscription struct {
	session     *Session
	kind        subscriptionKind
	instruments []Instrument
	callback    QuoteCallback
	done        chan struct{}
	finished    chan struct{}
	closeOnce   sync.Once
	wait        sync.WaitGroup
	closeErr    error
	errMu       sync.RWMutex
	runtimeErr  error
	closing     atomic.Bool
}

func (client *Client) SubscribeQuote(ctx context.Context, request SubscribeQuoteRequest, callback QuoteCallback) (*Subscription, error) {
	if callback == nil {
		return nil, &ValidationError{Field: "callback", Message: "must not be nil"}
	}
	if err := validateNonEmpty("instrument", string(request.Instrument)); err != nil {
		return nil, err
	}
	if request.Period == "" {
		request.Period = PeriodDay
	}
	if request.Count < 0 && (request.Start.IsZero() || request.End.IsZero()) {
		return nil, &ValidationError{Field: "time range", Message: "start and end are required when count is negative"}
	}
	adjustment := request.Adjustment
	if adjustment == "" {
		adjustment = AdjustmentNone
	}
	adjustmentNumber := map[Adjustment]int{AdjustmentNone: 0, AdjustmentFront: 1, AdjustmentBack: 2}[adjustment]
	session, err := client.NewSession(ctx)
	if err != nil {
		return nil, err
	}
	response, err := session.invoke(ctx, CapabilitySubscribeQuote, map[string]any{
		"stock_code": string(request.Instrument), "period": string(request.Period),
		"start_time": formatTDXTime(request.Start), "end_time": formatTDXTime(request.End),
		"count": request.Count, "dividend_type": adjustmentNumber,
	})
	if err != nil {
		session.discard()
		return nil, err
	}
	_ = response
	return newSubscription(session, subscriptionQuote, []Instrument{request.Instrument}, callback), nil
}

func (client *Client) SubscribeRealtime(ctx context.Context, instruments []Instrument, callback QuoteCallback) (*Subscription, error) {
	if callback == nil {
		return nil, &ValidationError{Field: "callback", Message: "must not be nil"}
	}
	if err := validateInstruments("instruments", instruments); err != nil {
		return nil, err
	}
	if len(instruments) > 100 {
		return nil, &ValidationError{Field: "instruments", Message: "subscription limit is 100"}
	}
	session, err := client.NewSession(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := session.invoke(ctx, CapabilitySubscribeRealtime, map[string]any{
		"type": 102, "stock_list": instrumentStrings(instruments), "sub_type": 0,
	}); err != nil {
		_ = session.Close()
		return nil, err
	}
	return newSubscription(session, subscriptionRealtime, instruments, callback), nil
}

func newSubscription(session *Session, kind subscriptionKind, instruments []Instrument, callback QuoteCallback) *Subscription {
	subscription := &Subscription{session: session, kind: kind, instruments: append([]Instrument(nil), instruments...), callback: callback, done: make(chan struct{}), finished: make(chan struct{})}
	subscription.wait.Add(1)
	go subscription.dispatch()
	return subscription
}

func (subscription *Subscription) dispatch() {
	defer subscription.wait.Done()
	defer close(subscription.finished)
	for {
		select {
		case <-subscription.done:
			return
		case <-subscription.session.lease.Done():
			if !subscription.closing.Load() {
				subscription.errMu.Lock()
				subscription.runtimeErr = subscription.session.lease.Err()
				subscription.errMu.Unlock()
			}
			_ = subscription.session.Close()
			return
		case raw := <-subscription.session.lease.Events():
			var object map[string]json.RawMessage
			if json.Unmarshal(raw, &object) != nil {
				continue
			}
			code, _ := responseScalar(object["Code"])
			errorID, _ := responseScalar(object["ErrorId"])
			event := QuoteEvent{Instrument: Instrument(code), ErrorID: errorID, Raw: append(RawValue(nil), raw...)}
			go func(event QuoteEvent) {
				defer func() { _ = recover() }()
				subscription.callback(event)
			}(event)
		}
	}
}

// Done closes when the subscription is explicitly closed or its pinned worker
// is lost.
func (subscription *Subscription) Done() <-chan struct{} {
	if subscription == nil {
		closed := make(chan struct{})
		close(closed)
		return closed
	}
	return subscription.finished
}

// Err reports an unexpected worker loss. A normal Close leaves Err nil.
func (subscription *Subscription) Err() error {
	if subscription == nil {
		return nil
	}
	subscription.errMu.RLock()
	defer subscription.errMu.RUnlock()
	return subscription.runtimeErr
}

func (subscription *Subscription) Instruments() []Instrument {
	if subscription == nil {
		return nil
	}
	return append([]Instrument(nil), subscription.instruments...)
}

func (subscription *Subscription) Close(ctx context.Context) error {
	if subscription == nil {
		return nil
	}
	subscription.closeOnce.Do(func() {
		subscription.closing.Store(true)
		if subscription.kind == subscriptionRealtime && !subscription.session.released.Load() {
			_, subscription.closeErr = subscription.session.invoke(ctx, CapabilityUnsubscribeRealtime, map[string]any{
				"type": 102, "stock_list": instrumentStrings(subscription.instruments), "sub_type": 1,
			})
		} else if subscription.kind == subscriptionQuote && !subscription.session.released.Load() {
			// SubscribeGPData has no matching unsubscribe export. Recycling this
			// process is the only way to prevent callback state leaking to the
			// next lease.
			subscription.session.lease.Invalidate()
		}
		close(subscription.done)
		subscription.wait.Wait()
		if err := subscription.session.Close(); subscription.closeErr == nil {
			subscription.closeErr = err
		}
		if subscription.closeErr == nil {
			subscription.closeErr = subscription.Err()
		}
	})
	return subscription.closeErr
}

func (subscription *Subscription) String() string {
	return fmt.Sprintf("TDX subscription(%v)", subscription.Instruments())
}
