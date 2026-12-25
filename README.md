<p align="center"><img src="https://res.cloudinary.com/saniales-github/image/upload/v1541856660/saniales/golang-crypto-trading-bot/logo.png" width="360"></p>
<p align="center">
  <a href="https://github.com/avelino/awesome-go#other-software"><img src="https://cdn.rawgit.com/sindresorhus/awesome/d7305f38d29fed78fa85652e3a63e154dd8e8829/media/badge.svg" alt="Listed on Awesome Go"></img></a>
  <a href="https://github.com/saniales/golang-crypto-trading-bot/actions"><img src="https://github.com/saniales/golang-crypto-trading-bot/workflows/Go%20Build/badge.svg?branch=develop" alt="Develop Branch Build Status"></img></a>
  <a href="https://godoc.org/github.com/saniales/golang-crypto-trading-bot"><img src="https://godoc.org/github.com/saniales/golang-crypto-trading-bot?status.svg" alt="Godoc reference"></a>
  <a href="https://github.com/saniales/golang-crypto-trading-bot/releases"><img src="https://img.shields.io/github/release/saniales/golang-crypto-trading-bot.svg" alt="Last Release"></a>
  <a href="https://github.com/saniales/golang-crypto-trading-bot/LICENSE"><img src="https://img.shields.io/github/license/saniales/golang-crypto-trading-bot.svg?maxAge=2592000" alt="License"></a>
  <a href="https://goreportcard.com/report/github.com/saniales/golang-crypto-trading-bot"><img src="https://goreportcard.com/badge/github.com/saniales/golang-crypto-trading-bot" alt="Goreportcard" /></a>
</p>

# Golang Crypto Trading Bot

A golang implementation of a console-based trading bot for cryptocurrency exchanges.

## Usage

Download a release or directly build the code from this repository.

``` bash
go get github.com/saniales/golang-crypto-trading-bot
```

If you need to, you can create a strategy and bind it to the bot:

``` go
import bot "github.com/saniales/golang-crypto-trading-bot/cmd"

func main() {
    bot.AddCustomStrategy(examples.MyStrategy)
    bot.Execute()
}
```

For strategy reference see the [Godoc documentation](https://godoc.org/github.com/saniales/golang-crypto-trading-bot).

Strategies can cancel an open order with `wrapper.CancelOrder(market, orderID)`,
using the ID returned by the order placement method. Cancellation errors are
returned to the caller, including when an order is no longer open. The HitBTC
and KuCoin clients and the unimplemented Bittrex V2 wrapper cannot safely cancel
individual orders and return `exchanges.ErrCancelOrderNotSupported`. In
simulation mode, market orders are filled immediately and limit orders are not
simulated, so there are no open simulated orders to cancel. Kraken placement
IDs may contain multiple transaction IDs; cancel each ID separately if that
occurs.

## Example: check the crowd mood before buying

`examples.CrowdMoodExample` is a custom strategy that asks the
[AssetFeed API](https://assetfeed.com/market-data/api?utm_source=github&utm_medium=pr&utm_campaign=integrations&utm_content=golang-crypto-trading-bot)
for the crowd mood of a coin, a daily index from 0 (very bearish) to 100 (very
bullish). It is an example and not a trading signal.

Set your API key in the `ASSETFEED_API_KEY` environment variable, bind the
strategy, and use `CrowdMoodExample` as the strategy name for a `BTC-USDT` market
in the configuration file:

```go
strategies.AddCustomStrategy(examples.CrowdMoodExample)
bot.Execute()
```

As written it only logs whether the check passed. To gate your own buy, pass a
function instead, and try it with `simulation_mode: true` first:

```go
strategies.AddCustomStrategy(examples.NewCrowdMoodStrategy(examples.CrowdMoodOptions{
    Coins:   map[string]string{"BTC-USDT": "bitcoin"}, // market name -> coin slug
    MinMood: 55,
    Buy: func(wrappers []exchanges.ExchangeWrapper, market *environment.Market) error {
        _, err := wrappers[0].BuyMarket(market, 0.001)
        return err
    },
}))
```

The strategy asks for the last 7 days once every 24 hours and uses the newest day
that has a value; the log also shows the average over those days. Set
`ASSETFEED_DAYS` to 3, 14, 30, 90, 180 or 365 for another period (longer ones
depend on the account). If the key is rejected or has no requests left, the log
says so and nothing is bought. Days with too few posts are `null` and are passed over, and
nothing is bought when the newest value is more than 4 days old or the request
fails. `Buy` is called at most once per market for each day of mood data while
the bot is running. An error from `Buy` stops the strategy, as with other
interval strategies.

## External logging

Applications embedding the bot can attach a logger before calling `Execute`:

```go
import (
    "log/slog"
    "os"

    bot "github.com/saniales/golang-crypto-trading-bot/cmd"
)

func main() {
    bot.SetLogger(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
    bot.Execute()
}
```

`SetLogger` accepts any concurrency-safe implementation of the `logging.Logger`
interface (`Info` and `Error` methods with slog-style key/value arguments).
For example, use a `slog` handler that exports to OpenTelemetry, or adapt another
logger to the interface. Bot lifecycle, strategy failures and exchange feed
errors are logged; interactive CLI output and custom strategy logging remain
the responsibility of the application. Passing `nil` restores the default
Logrus logger. Interrupts are logged before the process exits, rather than as
normal bot or strategy stop events. Do not include credentials in custom log
messages or attributes.

## Simulation Mode

If enabled, the bot will do paper trading, as it will execute fake orders in a sandbox environment.

A Fake balance for each coin must be specified for each exchange if simulation mode is enabled.

## Supported Exchanges

| Exchange Name | REST Supported    | Websocket Support |
| ------------- |------------------ | ----------------- |
| Bittrex       | Yes               | No                |
| Poloniex      | Yes               | Yes               |
| Kraken        | Yes (no withdraw) | No                |
| Bitfinex      | Yes               | Yes               |
| Binance       | Yes               | Yes               |
| Kucoin        | Yes               | No                |
| HitBtc        | Yes               | Yes               |

## Configuration file template

Create a configuration file from this example or run the `init` command of the compiled executable.

``` yaml
simulation_mode: true # if you want to enable simulation mode.
exchange_configs:
  - exchange: bitfinex
    public_key: bitfinex_public_key
    secret_key: bitfinex_secret_key
    deposit_addresses:
      BTC: bitfinex_deposit_address_btc
      ETH: bitfinex_deposit_address_eth
      ZEC: bitfinex_deposit_address_zec
    fake_balances: # used only if simulation mode is enabled, can be omitted if not enabled.
      BTC: 100
      ETH: 100
      ZEC: 100
      ETC: 100
  - exchange: hitbtc
    public_key: hitbtc_public_key
    secret_key: hitbtc_secret_key
    deposit_addresses:
      BTC : hitbtc_deposit_address_btc
      ETH: hitbtc_deposit_address_eth
      ZEC: hitbtc_deposit_address_zec
    fake_balances:
      BTC: 100
      ETH: 100
      ZEC: 100
      ETC: 100
strategies:
  - strategy: strategy_name
    markets:
      - market: ETH-BTC
        bindings:
        - exchange: bitfinex
          market_name: ETHBTC
        - exchange: hitbtc
          market_name: ETHBTC
      - market: ZEC-BTC
        bindings:
        - exchange: bitfinex
          market_name: ZECBTC
        - exchange: hitbtc
          market_name: ZECBTC
      - market: ETC-BTC
        bindings:
        - exchange: bitfinex
          market_name: ETCBTC
        - exchange: hitbtc
          market_name: ETCBTC
```

## Donate

Feel free to donate:

| METHOD  | ADDRESS                                     |
|-------- |-------------------------------------------- |
| Paypal  | https://paypal.me/AlessandroSanino          |
| BTC     | 1DVgmv6jkUiGrnuEv1swdGRyhQsZjX9MT3          |
| XVG     | DFstPiWFXjX8UCyUCxfeVpk6JkgaLBSNvS          |
| ETH     | 0x2fe7bd8a41e91e9284aada0055dbb15ecececf02  |
| USDT    | 18obCEVmbT6MHXDcPoFwnUuCmkttLbK5Xo          |
