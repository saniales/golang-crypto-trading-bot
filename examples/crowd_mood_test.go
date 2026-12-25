package examples

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/saniales/golang-crypto-trading-bot/environment"
	"github.com/saniales/golang-crypto-trading-bot/exchanges"
)

// The tests never call the real API: every reply below is invented.

// moodReply builds a get_chart_data reply for 7 days that ends two days before moodNow.
func moodReply(values ...string) string {
	points := make([]string, len(values))
	first := moodNow.AddDate(0, 0, -1-len(values))
	for i, value := range values {
		points[i] = fmt.Sprintf(`{"date":%q,"value":%s}`, first.AddDate(0, 0, i).Format("2006-01-02"), value)
	}
	return fmt.Sprintf(`{"success":true,"data":{"asset":{"class":"crypto","identifier":"bitcoin","name":"Bitcoin"},`+
		`"kind":"index","days":7,"series":[%s]},"meta":null}`, strings.Join(points, ","))
}

var moodNow = time.Date(2030, time.March, 10, 12, 0, 0, 0, time.UTC)

type moodTest struct {
	mood     *crowdMood
	markets  []*environment.Market
	requests []*http.Request
	bought   []string
	status   int
	body     string
	buyErr   error
}

func newMoodTest(t *testing.T, body string) *moodTest {
	t.Helper()
	t.Setenv(crowdMoodKeyVariable, "test-key")
	test := &moodTest{status: http.StatusOK, body: body, markets: []*environment.Market{{Name: "BTC-USDT"}}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		test.requests = append(test.requests, r)
		w.WriteHeader(test.status)
		fmt.Fprint(w, test.body)
	}))
	t.Cleanup(server.Close)
	test.mood = newCrowdMood(CrowdMoodOptions{
		Coins: map[string]string{"BTC-USDT": "bitcoin"},
		Buy: func(_ []exchanges.ExchangeWrapper, market *environment.Market) error {
			test.bought = append(test.bought, market.Name)
			return test.buyErr
		},
	})
	test.mood.baseURL = server.URL
	test.mood.now = func() time.Time { return moodNow }
	return test
}

func (test *moodTest) update(t *testing.T) {
	t.Helper()
	if err := test.mood.update(nil, test.markets); err != nil {
		t.Fatalf("update: %v", err)
	}
}

func (test *moodTest) wantBuys(t *testing.T, want int) {
	t.Helper()
	if len(test.bought) != want {
		t.Fatalf("got %d buys, want %d", len(test.bought), want)
	}
}

func TestCrowdMoodAsksForSevenDaysOfTheMappedCoin(t *testing.T) {
	test := newMoodTest(t, moodReply("40", "41", "42", "43", "44", "45", "62"))
	test.update(t)

	if len(test.requests) != 1 {
		t.Fatalf("got %d requests, want 1", len(test.requests))
	}
	request := test.requests[0]
	if request.URL.Path != "/get_chart_data" {
		t.Errorf("path = %q", request.URL.Path)
	}
	if got, want := request.URL.RawQuery, "class=crypto&days=7&identifier=bitcoin&kind=index"; got != want {
		t.Errorf("query = %q, want %q", got, want)
	}
	if got := request.Header.Get("Authorization"); got != "Bearer test-key" {
		t.Errorf("Authorization = %q", got)
	}
	test.wantBuys(t, 1)
}

func TestCrowdMoodComparesTheNewestDayWithTheMinimum(t *testing.T) {
	for name, tc := range map[string]struct {
		newest string
		buys   int
	}{
		"below":    {"49", 0},
		"equal":    {"50", 1},
		"above":    {"51", 1},
		"real low": {"0", 0},
	} {
		t.Run(name, func(t *testing.T) {
			test := newMoodTest(t, moodReply("90", "90", "90", "90", "90", "90", tc.newest))
			test.update(t)
			test.wantBuys(t, tc.buys)
		})
	}
}

func TestCrowdMoodSkipsNullDaysInsteadOfReadingThemAsZero(t *testing.T) {
	test := newMoodTest(t, moodReply("20", "20", "20", "null", "20", "70", "null"))
	test.update(t)
	test.wantBuys(t, 1)

	reading, err := test.mood.reading("bitcoin")
	if err != nil {
		t.Fatal(err)
	}
	if reading.value != 70 || reading.average != 30 || reading.date != "2030-03-07" {
		t.Errorf("reading = %+v, want 70 on 2030-03-07", reading)
	}
}

func TestCrowdMoodDoesNotBuyWithoutAUsableReading(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"all days null":      {http.StatusOK, moodReply("null", "null", "null", "null", "null", "null", "null")},
		"empty series":       {http.StatusOK, moodReply()},
		"only old values":    {http.StatusOK, moodReply("80", "80", "80", "null", "null", "null", "null")},
		"no data for coin":   {http.StatusUnprocessableEntity, `{"success":false}`},
		"not successful":     {http.StatusOK, `{"success":false,"data":null}`},
		"not JSON":           {http.StatusOK, `<html></html>`},
		"error with a value": {http.StatusInternalServerError, moodReply("80", "80", "80", "80", "80", "80", "80")},
	} {
		t.Run(name, func(t *testing.T) {
			test := newMoodTest(t, tc.body)
			test.status = tc.status
			test.update(t) // an error here would stop the IntervalStrategy
			test.wantBuys(t, 0)
		})
	}
}

func TestCrowdMoodBuysOncePerDayOfData(t *testing.T) {
	test := newMoodTest(t, moodReply("60", "60", "60", "60", "60", "60", "60"))
	test.update(t)
	test.update(t)
	test.wantBuys(t, 1)

	// The next day of data arrives.
	test.mood.now = func() time.Time { return moodNow.AddDate(0, 0, 1) }
	test.body = strings.ReplaceAll(test.body, "2030-03-08", "2030-03-09")
	test.update(t)
	test.wantBuys(t, 2)
}

func TestCrowdMoodReturnsBuyErrorsWithoutRetryingThatDay(t *testing.T) {
	test := newMoodTest(t, moodReply("60", "60", "60", "60", "60", "60", "60"))
	test.buyErr = errors.New("exchange rejected the order")
	if err := test.mood.update(nil, test.markets); !errors.Is(err, test.buyErr) {
		t.Fatalf("update = %v, want the buy error", err)
	}
	test.update(t)
	test.wantBuys(t, 1)
}

func TestCrowdMoodSkipsMarketsWithoutACoin(t *testing.T) {
	test := newMoodTest(t, moodReply("60", "60", "60", "60", "60", "60", "60"))
	test.markets = []*environment.Market{{Name: "ETH-BTC"}}
	test.update(t)
	test.wantBuys(t, 0)
	if len(test.requests) != 0 {
		t.Fatalf("got %d requests, want 0", len(test.requests))
	}
}

func TestCrowdMoodOnlyLogsWhenNoBuyFunctionIsSet(t *testing.T) {
	test := newMoodTest(t, moodReply("60", "60", "60", "60", "60", "60", "60"))
	test.mood.options.Buy = nil
	test.update(t)
}

func TestCrowdMoodNeedsAKey(t *testing.T) {
	strategy := NewCrowdMoodStrategy(CrowdMoodOptions{})
	t.Setenv(crowdMoodKeyVariable, "")
	if err := strategy.Model.Setup(nil, nil); err == nil || !strings.Contains(err.Error(), "ASSETFEED_API_KEY") {
		t.Fatalf("Setup = %v, want an error naming ASSETFEED_API_KEY", err)
	}
	t.Setenv(crowdMoodKeyVariable, "test-key")
	if err := strategy.Model.Setup(nil, nil); err != nil {
		t.Fatalf("Setup = %v", err)
	}
}

func TestCrowdMoodExample(t *testing.T) {
	if got := CrowdMoodExample.Name(); got != "CrowdMoodExample" {
		t.Errorf("name = %q", got)
	}
	if CrowdMoodExample.Interval != 24*time.Hour {
		t.Errorf("interval = %s", CrowdMoodExample.Interval)
	}
}

func TestCrowdMoodDaysSettingChangesTheRequest(t *testing.T) {
	test := newMoodTest(t, moodReply("60", "60", "60", "60", "60", "60", "60"))
	t.Setenv(crowdMoodDaysVariable, "30")
	test.update(t)
	if got := test.requests[0].URL.Query().Get("days"); got != "30" {
		t.Errorf("days = %q, want 30", got)
	}
}

func TestCrowdMoodRejectsUnknownDaysWithoutARequest(t *testing.T) {
	test := newMoodTest(t, moodReply("60", "60", "60", "60", "60", "60", "60"))
	t.Setenv(crowdMoodDaysVariable, "10")
	test.update(t)
	test.wantBuys(t, 0)
	if len(test.requests) != 0 {
		t.Fatalf("got %d requests, want 0", len(test.requests))
	}
	err := NewCrowdMoodStrategy(CrowdMoodOptions{}).Model.Setup(nil, nil)
	if err == nil || !strings.Contains(err.Error(), "ASSETFEED_DAYS must be one of") {
		t.Fatalf("Setup = %v", err)
	}
}

func TestCrowdMoodExplainsARefusalAndStops(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		error  string
		want   string
	}{
		"bad key":       {401, `{"code":"invalid_api_key"}`, "did not accept the key"},
		"blocked ip":    {429, `{"code":"too_many_invalid_keys"}`, "did not accept the key"},
		"used up":       {429, `{"code":"credits_exhausted"}`, "no requests left"},
		"not enough":    {429, `{"code":"insufficient_credits"}`, "no requests left"},
		"too fast":      {429, `{"code":"rate_limited"}`, "wait a minute"},
		"too many days": {403, `{"code":"tier_restricted"}`, "set ASSETFEED_DAYS to 7"},
		"account":       {403, `"account_blocked"`, "did not allow this account"},
	} {
		t.Run(name, func(t *testing.T) {
			test := newMoodTest(t, `{"success":false,"error":`+tc.error+`}`)
			test.status = tc.status
			test.markets = append(test.markets, &environment.Market{Name: "ETH-USDT"})
			test.mood.options.Coins["ETH-USDT"] = "ethereum"

			_, err := test.mood.reading("bitcoin")
			var refused refusedError
			if !errors.As(err, &refused) || !strings.Contains(err.Error(), tc.want) ||
				!strings.Contains(err.Error(), fmt.Sprintf("HTTP %d", tc.status)) {
				t.Fatalf("reading error = %v, want %q", err, tc.want)
			}
			test.requests = nil
			test.update(t)
			test.wantBuys(t, 0)
			if len(test.requests) != 1 {
				t.Fatalf("got %d requests, want 1", len(test.requests))
			}
		})
	}
}
