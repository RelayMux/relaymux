package api

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/protocol"
	"github.com/RelayMux/relaymux/internal/router"
)

const defaultNonStreamHeaderTimeout = 90 * time.Second

// WithNonStreamHeaderTimeout caps how long a non-streaming inference attempt waits
// for upstream response headers before cancelling and failing over.
func WithNonStreamHeaderTimeout(d time.Duration) Option {
	return func(o *serverOptions) {
		if d > 0 {
			o.nonStreamHeaderTimeout = d
		}
	}
}

// StreamTimeouts configures LLM stream body limits. A zero Idle uses the
// provider's timeout. The other zero values use the server defaults.
type StreamTimeouts struct {
	Idle, MaxDuration, Write, LeaseTTL time.Duration
}

func WithStreamTimeouts(limits StreamTimeouts) Option {
	return func(o *serverOptions) {
		if limits.Idle > 0 {
			o.streamTimeouts.Idle = limits.Idle
		}
		if limits.MaxDuration > 0 {
			o.streamTimeouts.MaxDuration = limits.MaxDuration
		}
		if limits.Write > 0 {
			o.streamTimeouts.Write = limits.Write
		}
		if limits.LeaseTTL > 0 {
			o.streamTimeouts.LeaseTTL = limits.LeaseTTL
		}
	}
}

var (
	errStreamIdle     = errors.New("upstream stream idle timeout")
	errStreamDuration = errors.New("upstream stream duration exceeded")
	errStreamRoutePin = errors.New("stream route lease renewal failed")
)

type inferenceStream struct {
	ctx         context.Context
	cancel      context.CancelCauseFunc
	limits      StreamTimeouts
	pinnedUntil time.Time
}

func (s *Server) inferenceContext(ctx context.Context, stream bool, budget time.Duration) (context.Context, context.CancelFunc, *inferenceStream) {
	if !stream {
		ctx, cancel := context.WithTimeout(ctx, budget)
		return ctx, cancel, nil
	}
	ctx, cancel := context.WithCancelCause(ctx)
	limits := s.streamTimeouts
	if limits.Idle <= 0 {
		limits.Idle = budget
	}
	return ctx, func() { cancel(nil) }, &inferenceStream{ctx: ctx, cancel: cancel, limits: limits}
}

type cancelOnCloseBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancelOnCloseBody) Close() error {
	defer b.cancel()
	return b.ReadCloser.Close()
}

func (s *Server) dispatchInference(req *http.Request, provider domain.Provider, opts egress.RequestOptions, stream *inferenceStream, budget time.Duration) (*http.Response, error) {
	if stream == nil {
		headerBudget := budget
		if s.nonStreamHeaderTimeout > 0 && s.nonStreamHeaderTimeout < headerBudget {
			headerBudget = s.nonStreamHeaderTimeout
		}
		opts.ResponseHeaderTimeout = headerBudget
		if provider.OutboundProfile.CloudProvider == "" {
			return s.egress.DoProvider(req, provider, opts)
		}
		// Bound cloud authentication + response headers without shortening body reading.
		ctx, cancel := context.WithCancel(req.Context())
		expired := make(chan struct{})
		timer := time.AfterFunc(headerBudget, func() {
			cancel()
			close(expired)
		})
		resp, err := s.egress.DoProvider(req.WithContext(ctx), provider, opts)
		if !timer.Stop() {
			<-expired
			if resp != nil {
				_ = resp.Body.Close()
			}
			if parentErr := req.Context().Err(); parentErr != nil {
				return nil, parentErr
			}
			return nil, context.DeadlineExceeded
		}
		if err != nil {
			cancel()
			return nil, err
		}
		resp.Body = &cancelOnCloseBody{ReadCloser: resp.Body, cancel: cancel}
		return resp, nil
	}
	opts.ResponseHeaderTimeout = budget
	if provider.OutboundProfile.CloudProvider == "" {
		return s.egress.DoProvider(req, provider, opts)
	}
	// Cloud authentication can issue its own HTTP calls before dispatching the
	// inference request. Include that work in the same response header budget.
	expired := make(chan struct{})
	timer := time.AfterFunc(budget, func() {
		stream.cancel(context.DeadlineExceeded)
		close(expired)
	})
	resp, err := s.egress.DoProvider(req, provider, opts)
	if !timer.Stop() {
		<-expired
		if resp != nil {
			_ = resp.Body.Close()
		}
		return nil, context.Cause(stream.ctx)
	}
	return resp, err
}

func readInferenceRejection(body io.Reader, stream *inferenceStream, budget time.Duration) []byte {
	if stream != nil {
		timer := time.AfterFunc(budget, func() { stream.cancel(errStreamIdle) })
		defer timer.Stop()
	}
	data, _ := io.ReadAll(io.LimitReader(body, 64*1024))
	return data
}

type streamIdleWatch struct {
	mu       sync.Mutex
	deadline time.Time
	timer    *time.Timer
}

func newStreamIdleWatch(period time.Duration, cancel context.CancelCauseFunc) *streamIdleWatch {
	w := &streamIdleWatch{deadline: time.Now().Add(period)}
	w.mu.Lock()
	w.timer = time.AfterFunc(period, func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.deadline.IsZero() {
			return
		}
		if remaining := time.Until(w.deadline); remaining > 0 {
			w.timer.Reset(remaining)
			return
		}
		w.deadline = time.Time{}
		cancel(errStreamIdle)
	})
	w.mu.Unlock()
	return w
}

func (w *streamIdleWatch) activity(period time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if now := time.Now(); now.Before(w.deadline) {
		w.deadline = now.Add(period)
	}
}

func (w *streamIdleWatch) stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.deadline = time.Time{}
	w.timer.Stop()
}

func (s *Server) renewInferenceStreamLease(stream *inferenceStream, reqID string) func() {
	if stream.pinnedUntil.IsZero() {
		return func() {}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		period := max(time.Nanosecond, stream.limits.LeaseTTL/3)
		ticker := time.NewTicker(period)
		defer ticker.Stop()
		expires := stream.pinnedUntil
		for {
			select {
			case <-stream.ctx.Done():
				return
			case <-ticker.C:
				next := time.Now().Add(stream.limits.LeaseTTL)
				if !next.After(expires) {
					continue
				}
				ctx, cancel := context.WithTimeout(stream.ctx, period)
				err := s.fullStore.RenewRouteCall(ctx, reqID, next)
				cancel()
				if err != nil {
					if stream.ctx.Err() == nil {
						s.logger.Error("stream route lease renewal failed", "request_id", reqID, "error", err)
						stream.cancel(errStreamRoutePin)
					}
					return
				}
				expires = next
			}
		}
	}()
	return func() { <-done }
}

type streamResponseWriter struct {
	w          http.ResponseWriter
	controller *http.ResponseController
	timeout    time.Duration
	abort      context.CancelCauseFunc
	failure    error
}

func (w *streamResponseWriter) withDeadline(send func() error) error {
	if w.failure != nil {
		return w.failure
	}
	err := w.controller.SetWriteDeadline(time.Now().Add(w.timeout))
	if err == nil || errors.Is(err, http.ErrNotSupported) {
		err = send()
	}
	if err != nil {
		w.failure = err
		w.abort(err)
	}
	_ = w.controller.SetWriteDeadline(time.Time{})
	return err
}

func (w *streamResponseWriter) flush() error {
	err := w.controller.Flush()
	if errors.Is(err, http.ErrNotSupported) {
		return nil
	}
	return err
}

func (w *streamResponseWriter) Write(data []byte) (n int, err error) {
	err = w.withDeadline(func() error {
		n, err = w.w.Write(data)
		if err != nil {
			return err
		}
		return w.flush()
	})
	return n, err
}

func (s *Server) relayInferenceStream(
	w http.ResponseWriter, r *http.Request, wire io.Reader, stream *inferenceStream, release func(),
	reqID string, cand router.Candidate, clientProto, upstreamProto domain.ProtocolType, model string, startedAt time.Time,
	onDelta func(string) error, session protocol.OutboundSession, responseGuard func(string) bool, scrubSecrets []string,
) (protocol.StreamMetrics, int, string, error) {
	idle := newStreamIdleWatch(stream.limits.Idle, stream.cancel)
	duration := time.AfterFunc(stream.limits.MaxDuration, func() { stream.cancel(errStreamDuration) })
	waitLease := s.renewInferenceStreamLease(stream, reqID)
	writer := &streamResponseWriter{w: w, controller: http.NewResponseController(w), timeout: stream.limits.Write, abort: stream.cancel}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	err := writer.withDeadline(func() error {
		w.WriteHeader(http.StatusOK)
		return writer.flush()
	})
	var metrics protocol.StreamMetrics
	if err == nil {
		metrics, err = protocol.RelaySessionStreamWithActivity(r.Context(), writer, nil, wire, clientProto, upstreamProto,
			model, startedAt, onDelta, func() { idle.activity(stream.limits.Idle) }, session, responseGuard)
	}

	idle.stop()
	duration.Stop()
	cause := context.Cause(stream.ctx)
	stream.cancel(nil)
	waitLease()
	release()

	var (
		statusCode int
		errCode    string
		failureErr error
	)
	switch {
	case writer.failure != nil:
		var netErr net.Error
		if errors.As(writer.failure, &netErr) && netErr.Timeout() {
			statusCode, errCode, failureErr = http.StatusGatewayTimeout, "downstream_write_timeout", writer.failure
		} else {
			statusCode, errCode = 499, "client_aborted"
		}
	case metrics.GuardrailBlocked:
		statusCode, errCode = http.StatusBadRequest, "content_blocked"
	case err == nil && (metrics.DoneSeen || metrics.Finished):
		if metrics.UpstreamFailed {
			statusCode, errCode, failureErr = http.StatusBadGateway, "upstream_terminal_error", errors.New("upstream terminal failure")
		} else {
			statusCode = http.StatusOK
		}
	case r.Context().Err() != nil:
		statusCode, errCode = 499, "client_aborted"
	default:
		// No error frame is needed when the upstream already sent its terminal.
		if !metrics.UpstreamTerminal {
			_ = protocol.WriteStreamErrorFrame(writer, nil, clientProto, metrics.OpenAnthropicBlocks, "upstream_stream_error", "upstream stream ended unexpectedly")
		}
		switch cause {
		case errStreamIdle:
			statusCode, errCode, failureErr = http.StatusGatewayTimeout, "upstream_idle_timeout", errStreamIdle
		case errStreamDuration:
			statusCode, errCode, failureErr = http.StatusGatewayTimeout, "upstream_stream_duration", errStreamDuration
		case errStreamRoutePin:
			statusCode, errCode, failureErr = http.StatusBadGateway, "upstream_route_lease_error", errStreamRoutePin
		default:
			failureErr = err
			if failureErr == nil {
				failureErr = io.ErrUnexpectedEOF
			}
			statusCode, errCode = http.StatusBadGateway, "upstream_stream_error"
		}
	}

	if errCode != "" && statusCode >= http.StatusInternalServerError {
		causeStr := ""
		if cause != nil {
			causeStr = egress.ScrubCredentials(cause.Error(), scrubSecrets...)
		}
		errStr := ""
		if err != nil {
			errStr = egress.ScrubCredentials(err.Error(), scrubSecrets...)
		}
		s.logger.Warn("upstream inference stream interrupted",
			"request_id", reqID,
			"provider_id", cand.Provider.ID,
			"route_id", cand.Route.ID,
			"model_id", model,
			"client_proto", string(clientProto),
			"upstream_proto", string(upstreamProto),
			"error_code", errCode,
			"cause", causeStr,
			"err", errStr,
			"last_event", metrics.LastEvent,
			"bytes_read", metrics.BytesRead,
			"ttft_ms", metrics.TTFTMs,
			"generation_ms", metrics.GenerationMS,
			"duration_ms", int(time.Since(startedAt).Milliseconds()),
		)
	}
	return metrics, statusCode, errCode, failureErr
}
