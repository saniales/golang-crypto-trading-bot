// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.
//
// You should have received a copy of the GNU General Public License
// along with this program. If not, see <http://www.gnu.org/licenses/>.

package examples

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"sync"
	"time"

	"github.com/saniales/golang-crypto-trading-bot/environment"
	"github.com/saniales/golang-crypto-trading-bot/exchanges"
	"github.com/saniales/golang-crypto-trading-bot/logging"
	"github.com/saniales/golang-crypto-trading-bot/strategies"
)

// This example asks the AssetFeed API for the crowd mood of a coin before it buys.
// The mood is a daily index from 0 (very bearish) to 100 (very bullish).
// It is an example and not a trading signal.
//
// API reference: https://assetfeed.com/market-data/api?utm_source=github&utm_medium=pr&utm_campaign=integrations&utm_content=golang-crypto-trading-bot

const (
	crowdMoodKeyVariable  = "ASSETFEED_API_KEY"
	crowdMoodURL          = "https://api.assetfeed.com/api/v2"
	crowdMoodDaysVariable = "ASSETFEED_DAYS"
	// The newest days can arrive late, but an older value no longer describes the crowd today.
	crowdMoodMaxAgeDays = 4
)

// CrowdMoodOptions configures the crowd mood strategy.
type CrowdMoodOptions struct {
	// Coins maps a market name from the configuration file to an AssetFeed coin
	// slug, for example "BTC-USDT" to "bitcoin". Other markets are skipped.
	Coins map[string]string
	// MinMood is the lowest mood that lets the buy through. Zero means 50.
	MinMood float64
	// Buy is called when the mood is at least MinMood, at most once per market
	// for each day of mood data while the bot is running. When nil, the strategy
	// only logs the result and places no orders.
	Buy func([]exchanges.ExchangeWrapper, *environment.Market) error
}

type crowdMoodReading struct {
	date    string
	value   float64
	average float64 // over all days read that have a value
}

// refusedError means the API turned the key down, so asking again will not help.
type refusedError string

func (err refusedError) Error() string { return string(err) }

// crowdMoodDays returns the number of days to ask for: ASSETFEED_DAYS, or 7.
// Longer periods depend on the account.
func crowdMoodDays() (string, error) {
	switch days := os.Getenv(crowdMoodDaysVariable); days {
	case "":
		return "7", nil
	case "3", "7", "14", "30", "90", "180", "365":
		return days, nil
	}
	return "", errors.New(crowdMoodDaysVariable + " must be one of 3, 7, 14, 30, 90, 180 or 365")
}

// refusal says why the key was turned down, from the status and the error code.
func refusal(response *http.Response) error {
	var reply struct {
		Error json.RawMessage `json:"error"`
	}
	var detail struct {
		Code string `json:"code"`
	}
	// The error is an object with a code, or for account blocks a plain string.
	if json.NewDecoder(response.Body).Decode(&reply) == nil {
		_ = json.Unmarshal(reply.Error, &detail)
	}
	reason := "AssetFeed did not allow this account to load data"
	switch {
	case response.StatusCode == http.StatusUnauthorized || detail.Code == "too_many_invalid_keys":
		reason = "AssetFeed did not accept the key (ASSETFEED_API_KEY)"
	case detail.Code == "rate_limited":
		reason = "too many AssetFeed requests at once, wait a minute"
	case response.StatusCode == http.StatusTooManyRequests:
		reason = "this AssetFeed key has no requests left for now"
	case detail.Code == "tier_restricted":
		reason = "this key cannot load that many days, set ASSETFEED_DAYS to 7"
	}
	return refusedError(fmt.Sprintf("%s (HTTP %d)", reason, response.StatusCode))
}

type crowdMood struct {
	options CrowdMoodOptions
	client  *http.Client
	baseURL string
	now     func() time.Time

	mu    sync.Mutex
	acted map[string]string // market name -> date of the reading already used
}

func newCrowdMood(options CrowdMoodOptions) *crowdMood {
	if options.MinMood == 0 {
		options.MinMood = 50
	}
	return &crowdMood{
		options: options,
		client:  &http.Client{Timeout: 15 * time.Second},
		baseURL: crowdMoodURL,
		now:     time.Now,
		acted:   make(map[string]string),
	}
}

// NewCrowdMoodStrategy returns a strategy named "CrowdMoodExample" that checks the
// crowd mood once a day and calls options.Buy only when the mood is high enough.
// It reads the API key from the ASSETFEED_API_KEY environment variable.
func NewCrowdMoodStrategy(options CrowdMoodOptions) strategies.IntervalStrategy {
	mood := newCrowdMood(options)
	return strategies.IntervalStrategy{
		Model: strategies.StrategyModel{
			Name: "CrowdMoodExample",
			Setup: func([]exchanges.ExchangeWrapper, []*environment.Market) error {
				if os.Getenv(crowdMoodKeyVariable) == "" {
					return errors.New(crowdMoodKeyVariable + " is not set")
				}
				_, err := crowdMoodDays()
				return err
			},
			OnUpdate: mood.update,
			OnError: func(err error) {
				fmt.Println(err)
			},
		},
		// The index is calculated once a day, so asking more often adds nothing.
		Interval: 24 * time.Hour,
	}
}

// CrowdMoodExample checks the mood of Bitcoin for the BTC-USDT market and only logs
// the result. Use NewCrowdMoodStrategy to add your own buy logic.
var CrowdMoodExample = NewCrowdMoodStrategy(CrowdMoodOptions{
	Coins: map[string]string{"BTC-USDT": "bitcoin"},
})

// update checks every market. A failed or empty reply only skips the buy, because
// IntervalStrategy stops for good when OnUpdate returns an error.
func (mood *crowdMood) update(wrappers []exchanges.ExchangeWrapper, markets []*environment.Market) error {
	for _, market := range markets {
		coin, ok := mood.options.Coins[market.Name]
		if !ok {
			logging.Info("Crowd mood: no coin set for market, skipped", "market", market.Name)
			continue
		}
		reading, err := mood.reading(coin)
		if err != nil {
			logging.Error("Crowd mood: no reading, buy skipped: "+err.Error(), "market", market.Name)
			var refused refusedError
			if errors.As(err, &refused) {
				break
			}
			continue
		}
		details := []any{"market", market.Name, "mood", reading.value, "average", reading.average, "minimum", mood.options.MinMood, "date", reading.date}
		if reading.value < mood.options.MinMood {
			logging.Info("Crowd mood: below minimum, buy skipped", details...)
			continue
		}
		if !mood.claim(market.Name, reading.date) {
			continue
		}
		logging.Info("Crowd mood: check passed", details...)
		if mood.options.Buy == nil {
			continue
		}
		if err := mood.options.Buy(wrappers, market); err != nil {
			return err
		}
	}
	return nil
}

// claim reports whether this day of data has not been used for the market yet.
func (mood *crowdMood) claim(market, date string) bool {
	mood.mu.Lock()
	defer mood.mu.Unlock()
	if date <= mood.acted[market] {
		return false
	}
	mood.acted[market] = date
	return true
}

// reading returns the newest day that has a value. A null value is a day with too
// few posts to tell, not a zero, so such days are passed over.
func (mood *crowdMood) reading(coin string) (crowdMoodReading, error) {
	var none crowdMoodReading

	days, err := crowdMoodDays()
	if err != nil {
		return none, err
	}
	query := url.Values{"class": {"crypto"}, "identifier": {coin}, "kind": {"index"}, "days": {days}}
	request, err := http.NewRequest(http.MethodGet, mood.baseURL+"/get_chart_data?"+query.Encode(), nil)
	if err != nil {
		return none, err
	}
	request.Header.Set("Authorization", "Bearer "+os.Getenv(crowdMoodKeyVariable))
	response, err := mood.client.Do(request)
	if err != nil {
		return none, err
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests:
		return none, refusal(response)
	}
	if response.StatusCode != http.StatusOK {
		return none, fmt.Errorf("AssetFeed API: HTTP %d for %s", response.StatusCode, coin)
	}

	var reply struct {
		Success bool `json:"success"`
		Data    struct {
			Series []struct {
				Date  string   `json:"date"`
				Value *float64 `json:"value"`
			} `json:"series"`
		} `json:"data"`
	}
	if err := json.NewDecoder(response.Body).Decode(&reply); err != nil {
		return none, fmt.Errorf("AssetFeed API: %w", err)
	}
	if !reply.Success {
		return none, fmt.Errorf("AssetFeed API: request for %s was not successful", coin)
	}

	newest := none
	sum, count := 0.0, 0
	for _, point := range reply.Data.Series {
		if point.Value == nil {
			continue
		}
		sum, count = sum+*point.Value, count+1
		if point.Date > newest.date {
			newest = crowdMoodReading{date: point.Date, value: *point.Value}
		}
	}
	if count > 0 {
		newest.average = math.Round(sum/float64(count)*10) / 10
	}
	oldest := mood.now().UTC().AddDate(0, 0, -crowdMoodMaxAgeDays).Format("2006-01-02")
	if newest.date < oldest {
		return none, fmt.Errorf("AssetFeed API: no mood value for %s in the last %d days", coin, crowdMoodMaxAgeDays)
	}
	return newest, nil
}
