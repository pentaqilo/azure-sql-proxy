package metrics

import (
	"sync/atomic"
)

var Active, Total, Failed, Sent, Received atomic.Int64
var DurationNS, LatencyNS, Refreshes, RefreshErrors, SocksErrors, TlsErrors atomic.Int64
