// Package engine implements the two bulk-upload processing strategies
// (v1 sequential, v2 optimized/parallel) against TiDB Cloud, reporting
// live progress and phase timing into a *jobs.Job as they run.
package engine

import (
	"fmt"
	"time"
)

var wib = time.FixedZone("WIB", 7*60*60)

func nowStr() string {
	return time.Now().In(wib).Format("2006-01-02 15:04:05")
}

// RunOptions carries the user-supplied parameters for one upload run,
// equivalent to the Python tools' CLI flags.
type RunOptions struct {
	VersionName  string
	ActivityName string
	ArchiveType  string
	StartDate    string
	EndDate      string
	AccountID    int64
	Workers      int // v2 only
}

func (o RunOptions) archiveFileName() string {
	return fmt.Sprintf("<storage_url>/%s.xlsx", o.VersionName)
}

// groupKey identifies one city_rate or district_rate header.
type groupKey struct {
	origin, destination, product, service string
}
