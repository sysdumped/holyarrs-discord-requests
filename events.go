package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

// event is what HolyArrs hands a plugin: what happened and to which title,
// never who did it.
type event struct {
	Topic   string `json:"topic"`
	Kind    string `json:"kind"`
	ID      int64  `json:"id"`
	TitleID int64  `json:"title_id"`
	Summary string `json:"summary"`
}

var errRefused = errors.New("refused")

// events long-polls HolyArrs' events hook and calls on for each event.
// HolyArrs holds a poll up to 25 seconds and answers 204 when nothing came.
type events struct {
	target, token string
	client        *http.Client
	log           *log.Logger
	pause         func(ctx context.Context, d time.Duration) bool
}

func newEvents(target, token string, l *log.Logger) *events {
	return &events{target: strings.TrimRight(target, "/"), token: token, log: l, pause: sleep,
		client: &http.Client{Timeout: 40 * time.Second, Transport: &http.Transport{Proxy: nil}}}
}

func (e *events) run(ctx context.Context, on func(event)) {
	var wait time.Duration
	for ctx.Err() == nil {
		began := time.Now()
		ev, err := e.next(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			if errors.Is(err, errRefused) {
				wait = time.Minute
				e.log.Printf("events: HolyArrs refused the plugin; approve alerts.events.subscribe on the Plugins page. Asking again in %s", wait)
			} else {
				wait = min(max(2*wait, time.Second), time.Minute)
				e.log.Printf("events: HolyArrs did not answer (%v); asking again in %s", err, wait)
			}
			if !e.pause(ctx, wait) {
				return
			}
			continue
		}
		wait = 0
		if ev == nil {
			if time.Since(began) < time.Second && !e.pause(ctx, time.Second) {
				return
			}
			continue
		}
		on(*ev)
	}
}

func (e *events) next(ctx context.Context) (*event, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.target+"/api/v1/plugin-hooks/events", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+e.token)
	resp, err := e.client.Do(req)
	if err != nil {
		return nil, plain(err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent:
		return nil, nil
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, errRefused
	default:
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	var j struct {
		Op      string          `json:"op"`
		Payload json.RawMessage `json:"payload"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&j); err != nil {
		return nil, errors.New("an event could not be read")
	}
	var ev event
	if err := json.Unmarshal(j.Payload, &ev); err != nil {
		return nil, errors.New("an event could not be read")
	}
	return &ev, nil
}
