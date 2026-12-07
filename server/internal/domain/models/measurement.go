package models

import "time"

type Measurement struct {
	Device_id   string
	Room        string
	Measured_at time.Time
	Received_at time.Time
	Temperature *float64
	Humidity    *float64
	Co2         *int
}

// HistoryPoint is an aggregated value over one time bucket.
// A nil value means there were only NULL values in the bucket.
type HistoryPoint struct {
	Time        time.Time // start of the bucket, UTC
	Temperature *float64
	Humidity    *float64
	Co2         *float64 // average, therefore a float
}
