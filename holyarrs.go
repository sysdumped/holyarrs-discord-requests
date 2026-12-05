package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// holyarrs calls HolyArrs' API with the plugin token. Requests are made for
// the one person who linked the plugin (X-Holyarrs-For-User); everything
// else is read as the plugin itself.
type holyarrs struct {
	base   string
	token  string
	client *http.Client
}

func newHolyArrs(base, token string) *holyarrs {
	return &holyarrs{base: strings.TrimRight(base, "/"), token: token,
		// HolyArrs is on loopback, which never goes through the proxy.
		client: &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{Proxy: nil}}}
}

// apiError is HolyArrs refusing a call; Body holds its JSON answer.
type apiError struct {
	Status int
	Msg    string
	Body   map[string]any
}

func (e *apiError) Error() string {
	if e.Msg != "" {
		return fmt.Sprintf("HolyArrs answered %d: %s", e.Status, e.Msg)
	}
	return fmt.Sprintf("HolyArrs answered %d", e.Status)
}

func (h *holyarrs) do(ctx context.Context, method, path string, forUser int64, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, h.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+h.token)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if forUser > 0 {
		req.Header.Set("X-Holyarrs-For-User", strconv.FormatInt(forUser, 10))
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return fmt.Errorf("HolyArrs could not be reached: %w", plain(err))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		e := &apiError{Status: resp.StatusCode}
		if json.Unmarshal(raw, &e.Body) == nil {
			if s, ok := e.Body["error"].(string); ok {
				e.Msg = s
			}
		}
		return e
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("HolyArrs' answer could not be read: %w", err)
	}
	return nil
}

// askBrief is the open request for a title, as lookups show it.
type askBrief struct {
	ID         int64  `json:"id"`
	State      string `json:"state"`
	StateLabel string `json:"state_label"`
}

// found is one search result of any kind.
type found struct {
	Kind     string // movie, show, artist
	Ref      string // the id a request is made by: tmdb:1, tvdb:2, mbid:…
	Name     string
	Year     int
	Overview string
	Poster   string
	TitleID  int64 // in the Library already, when set
	NeverAdd bool
	Ask      *askBrief
}

// lookupMovies searches movies by name, or one by "tmdb:<id>".
func (h *holyarrs) lookupMovies(ctx context.Context, term string) ([]found, error) {
	var out struct {
		Movies []struct {
			Name     string            `json:"name"`
			Year     int               `json:"year"`
			Overview string            `json:"overview"`
			IDs      map[string]string `json:"ids"`
			Poster   string            `json:"poster"`
			TitleID  int64             `json:"title_id"`
			NeverAdd bool              `json:"never_add"`
			Ask      *askBrief         `json:"ask"`
		} `json:"movies"`
	}
	if err := h.do(ctx, http.MethodGet, "/api/v1/titles/lookup?term="+url.QueryEscape(term), 0, nil, &out); err != nil {
		return nil, err
	}
	var fs []found
	for _, m := range out.Movies {
		if m.IDs["tmdb"] == "" {
			continue // a movie is asked for by its TMDB id only
		}
		fs = append(fs, found{Kind: "movie", Ref: "tmdb:" + m.IDs["tmdb"], Name: m.Name, Year: m.Year, Overview: m.Overview,
			Poster: m.Poster, TitleID: m.TitleID, NeverAdd: m.NeverAdd, Ask: m.Ask})
	}
	return fs, nil
}

// showRef is the id a show is asked for by: TMDB first, then the others.
func showRef(ids map[string]string) string {
	for _, k := range []string{"tmdb", "tvdb", "tvmaze", "imdb"} {
		if ids[k] != "" {
			return k + ":" + ids[k]
		}
	}
	return ""
}

// lookupShows searches shows by name, or one by "tmdb:<id>" and the like.
func (h *holyarrs) lookupShows(ctx context.Context, term string) ([]found, error) {
	var out struct {
		Shows []struct {
			Name     string            `json:"name"`
			Year     int               `json:"year"`
			Overview string            `json:"overview"`
			IDs      map[string]string `json:"ids"`
			Poster   string            `json:"poster"`
			TitleID  int64             `json:"title_id"`
			NeverAdd bool              `json:"never_add"`
			Ask      *askBrief         `json:"ask"`
		} `json:"shows"`
	}
	if err := h.do(ctx, http.MethodGet, "/api/v1/shows/lookup?term="+url.QueryEscape(term), 0, nil, &out); err != nil {
		return nil, err
	}
	var fs []found
	for _, s := range out.Shows {
		ref := showRef(s.IDs)
		if ref == "" {
			continue
		}
		fs = append(fs, found{Kind: "show", Ref: ref, Name: s.Name, Year: s.Year, Overview: s.Overview,
			Poster: s.Poster, TitleID: s.TitleID, NeverAdd: s.NeverAdd, Ask: s.Ask})
	}
	return fs, nil
}

// album is one of an artist's albums that can be asked for.
type album struct {
	MBID        string `json:"mbid"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	ReleaseDate string `json:"release_date"`
	Kept        bool   `json:"kept"`
}

type artistFound struct {
	found
	Disambiguation string
	Albums         []album
}

// lookupArtists searches artists by name, or one by "mbid:<id>" with its
// albums. A name HolyArrs has not seen yet answers "pending" at first, so it
// asks again for a few seconds.
func (h *holyarrs) lookupArtists(ctx context.Context, term string, albums bool) ([]artistFound, error) {
	q := "/api/v1/artists/lookup?term=" + url.QueryEscape(term)
	if albums {
		q += "&albums=true"
	}
	var out struct {
		Artists []struct {
			MBID           string    `json:"mbid"`
			Name           string    `json:"name"`
			Disambiguation string    `json:"disambiguation"`
			Image          string    `json:"image"`
			TitleID        int64     `json:"title_id"`
			NeverAdd       bool      `json:"never_add"`
			Ask            *askBrief `json:"ask"`
			AskAlbums      []album   `json:"ask_albums"`
		} `json:"artists"`
		Pending bool `json:"pending"`
	}
	for try := 0; ; try++ {
		out.Artists, out.Pending = nil, false // fields a later answer leaves out
		err := h.do(ctx, http.MethodGet, q, 0, nil, &out)
		var ae *apiError
		busy := errors.As(err, &ae) && ae.Status == http.StatusTooManyRequests
		if err != nil && !busy {
			return nil, err
		}
		if !busy && !out.Pending {
			break
		}
		if try >= 6 || !sleep(ctx, 2*time.Second) {
			if err != nil {
				return nil, err
			}
			break
		}
	}
	var fs []artistFound
	for _, a := range out.Artists {
		if a.MBID == "" {
			continue
		}
		fs = append(fs, artistFound{found: found{Kind: "artist", Ref: "mbid:" + a.MBID, Name: a.Name, Poster: h.picture(a.Image),
			TitleID: a.TitleID, NeverAdd: a.NeverAdd, Ask: a.Ask}, Disambiguation: a.Disambiguation, Albums: a.AskAlbums})
	}
	return fs, nil
}

// picture keeps only full https picture links: HolyArrs' own picture
// routes are on its local address, which Discord can't reach.
func (h *holyarrs) picture(u string) string {
	if strings.HasPrefix(u, "https://") {
		return u
	}
	return ""
}

// lookup finds one title again by its request id, for its current state.
func (h *holyarrs) lookup(ctx context.Context, kind, ref string) (*found, error) {
	var fs []found
	var err error
	switch kind {
	case "movie":
		fs, err = h.lookupMovies(ctx, ref)
	case "show":
		fs, err = h.lookupShows(ctx, ref)
	case "artist":
		var as []artistFound
		as, err = h.lookupArtists(ctx, ref, false)
		for _, a := range as {
			fs = append(fs, a.found)
		}
	default:
		return nil, fmt.Errorf("unknown kind %q", kind)
	}
	if err != nil {
		return nil, err
	}
	for i := range fs {
		if fs[i].Ref == ref || (kind == "show" && len(fs) == 1) {
			return &fs[i], nil
		}
	}
	return nil, nil
}

// askResult is HolyArrs' answer to a request.
type askResult struct {
	Ask struct {
		ID         int64  `json:"id"`
		State      string `json:"state"`
		StateLabel string `json:"state_label"`
		TitleID    *int64 `json:"title_id"`
	} `json:"ask"`
	Joined  bool `json:"joined"`
	Already bool `json:"already"`
}

// ask makes a request for user: a movie, a whole show, or an artist (all of
// it, or the albums named).
func (h *holyarrs) ask(ctx context.Context, user int64, kind, ref string, albums []string) (askResult, error) {
	in := map[string]any{"id": ref, "kind": kind}
	if len(albums) > 0 {
		in["albums"] = albums
	}
	var out askResult
	err := h.do(ctx, http.MethodPost, "/api/v1/asks", user, in, &out)
	return out, err
}

// linked is the person who linked the plugin, 0 when nobody did.
func (h *holyarrs) linked(ctx context.Context) (int64, error) {
	var out struct {
		Links []struct {
			UserID int64 `json:"user_id"`
		} `json:"links"`
	}
	if err := h.do(ctx, http.MethodGet, "/api/v1/plugin-hooks/links", 0, nil, &out); err != nil {
		return 0, err
	}
	for _, l := range out.Links {
		if l.UserID > 0 {
			return l.UserID, nil
		}
	}
	return 0, nil
}

// linkCode asks HolyArrs for a code a person enters under My account,
// Linked plugins, to let the plugin make requests for them.
func (h *holyarrs) linkCode(ctx context.Context) (string, time.Time, error) {
	var out struct {
		Code    string    `json:"code"`
		Expires time.Time `json:"expires"`
	}
	err := h.do(ctx, http.MethodPost, "/api/v1/plugin-hooks/link", 0, map[string]string{"external": "Discord bot"}, &out)
	return out.Code, out.Expires, err
}

// plain is a connection error without the address it was made to.
func plain(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
