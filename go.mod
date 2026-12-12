module github.com/bytebanger-nl/homeenergywatch

go 1.26.0

toolchain go1.27.5

require (
	codeberg.org/go-pdf/fpdf v0.12.0
	github.com/caddyserver/certmagic v0.25.6
	github.com/grandcat/zeroconf v1.0.0
	github.com/hkontrol/hkontroller v0.0.0-20230308084657-4df431f26f16
	github.com/libdns/cloudflare v0.2.2
	go.uber.org/zap v1.28.0
	golang.org/x/sys v0.51.0
	modernc.org/sqlite v1.64.0
)

require (
	github.com/caddyserver/zerossl v0.1.6 // indirect
	github.com/cenkalti/backoff v2.2.1+incompatible // indirect
	github.com/dustin/go-humanize v1.1.0 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/hkontrol/dnssd v0.0.0-20230308075609-ab9bce8c8a98 // indirect
	github.com/klauspost/cpuid/v2 v2.4.0 // indirect
	github.com/libdns/libdns v1.1.1 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/mholt/acmez/v3 v3.1.7 // indirect
	github.com/miekg/dns v1.1.73 // indirect
	github.com/ncruces/go-strftime v1.1.0 // indirect
	github.com/olebedev/emitter v0.0.0-20190110104742-e8d1457e6aee // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	github.com/tadglines/go-pkgs v0.0.0-20210623144937-b983b20f54f9 // indirect
	github.com/xiam/to v0.0.0-20200126224905-d60d31e03561 // indirect
	github.com/zeebo/blake3 v0.2.4 // indirect
	go.uber.org/multierr v1.11.0 // indirect
	go.uber.org/zap/exp v0.3.0 // indirect
	golang.org/x/crypto v0.60.0 // indirect
	golang.org/x/net v0.64.0 // indirect
	golang.org/x/text v0.44.0 // indirect
	modernc.org/libc v1.80.1 // indirect
	modernc.org/mathutil v1.7.1 // indirect
	modernc.org/memory v1.12.1 // indirect
)

replace github.com/hkontrol/hkontroller => ./third_party/hkontroller
