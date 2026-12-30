// Package metno reads forecasts of the Norwegian Meteorological Institute,
// which cover the whole world and may be used commercially under CC BY 4.0.
// Its terms: https://api.met.no/doc/TermsOfService
package metno

import (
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

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/weather/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/weather/domain"
)

const (
	// DefaultURL is the public service.
	DefaultURL = "https://api.met.no"

	path = "/weatherapi/locationforecast/2.0/compact"
	// An answer has about 40 kB.
	maxAnswer = 2 << 20
)

// Client asks the service. Contact is a website or mail address and required:
// the service blocks callers it cannot reach.
type Client struct {
	base    string
	contact string
	http    *http.Client
}

func New(base, contact string) *Client {
	if base == "" {
		base = DefaultURL
	}
	return &Client{base: strings.TrimRight(base, "/"), contact: contact, http: &http.Client{Timeout: 10 * time.Second}}
}

type answer struct {
	Properties struct {
		Meta struct {
			UpdatedAt time.Time `json:"updated_at"`
			Units     struct {
				AirTemperature string `json:"air_temperature"`
			} `json:"units"`
		} `json:"meta"`
		Timeseries []struct {
			Time time.Time `json:"time"`
			Data struct {
				Instant struct {
					Details struct {
						AirTemperature *float64 `json:"air_temperature"`
					} `json:"details"`
				} `json:"instant"`
			} `json:"data"`
		} `json:"timeseries"`
	} `json:"properties"`
}

// Forecast implements app.Source. The version is the Last-Modified of the answer.
func (c *Client) Forecast(ctx context.Context, p domain.Place, version string) (app.Forecast, bool, error) {
	// More than four decimals are refused by the service.
	q := url.Values{
		"lat": {strconv.FormatFloat(p.Lat, 'f', 4, 64)}, "lon": {strconv.FormatFloat(p.Lon, 'f', 4, 64)}, "altitude": {strconv.Itoa(p.AltM)},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path+"?"+q.Encode(), nil)
	if err != nil {
		return app.Forecast{}, false, err
	}
	req.Header.Set("User-Agent", "hajj-cc-be/1.0 "+c.contact)
	if version != "" {
		req.Header.Set("If-Modified-Since", version)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return app.Forecast{}, false, err
	}
	defer res.Body.Close()
	// Without a readable date it stays zero, and the caller's shortest pause holds.
	expires, _ := http.ParseTime(res.Header.Get("Expires"))
	switch res.StatusCode {
	case http.StatusOK, http.StatusNonAuthoritativeInfo: // 203 announces the end of this version of the service
	case http.StatusNotModified:
		return app.Forecast{Expires: expires}, true, nil
	default:
		return app.Forecast{}, false, fmt.Errorf("metno: status %d", res.StatusCode)
	}
	var a answer
	if err := json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(&a); err != nil {
		return app.Forecast{}, false, fmt.Errorf("metno: %w", err)
	}
	if u := a.Properties.Meta.Units.AirTemperature; u != "celsius" {
		return app.Forecast{}, false, fmt.Errorf("metno: temperature in %q", u)
	}
	f := app.Forecast{IssuedAt: a.Properties.Meta.UpdatedAt, Expires: expires, Version: res.Header.Get("Last-Modified")}
	for _, x := range a.Properties.Timeseries {
		if t := x.Data.Instant.Details.AirTemperature; t != nil {
			f.Series = append(f.Series, domain.Point{At: x.Time, Celsius: *t})
		}
	}
	if len(f.Series) == 0 {
		return app.Forecast{}, false, errors.New("metno: no temperatures in the answer")
	}
	return f, false, nil
}
