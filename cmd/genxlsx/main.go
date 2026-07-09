// Command genxlsx generates a sample bulk-upload .xlsx (city_rate +
// district_rate sheets) for load-testing the server at a given scale.
//
// IMPORTANT: --districts-per-city must match the value you pass to
// `-setup` for the engine you're testing against, since district_rate
// rows reference district codes that must already exist as seeded master
// data (same naming scheme as internal/dbconn/seed.go: <city code>D<n>).
//
// Usage:
//
//	go run ./cmd/genxlsx --districts-per-city 500   --out sample_data/bulk_upload_10000.xlsx
//	go run ./cmd/genxlsx --districts-per-city 5000  --out sample_data/bulk_upload_100000.xlsx
//	go run ./cmd/genxlsx --districts-per-city 50000 --out sample_data/bulk_upload_1000000.xlsx
package main

import (
	"flag"
	"fmt"
	"log"
	"math/rand"

	"github.com/xuri/excelize/v2"
)

var cities = []string{"CGK", "JOG", "DPS", "SUB", "BDO"}

var weightTiers = [][2]float64{{1, 10}, {11, 20}, {21, 50}, {51, 1000}}

// districtCode mirrors internal/dbconn/seed.go's naming exactly, so
// generated rows reference codes that will actually exist once -setup has
// been run with the same --districts-per-city value.
func districtCode(cityCode string, n, width int) string {
	return fmt.Sprintf("%sD%0*d", cityCode, width, n)
}

func main() {
	districtsPerCity := flag.Int("districts-per-city", 500, "must match the -setup value for this scale")
	out := flag.String("out", "sample.xlsx", "output .xlsx path")
	seed := flag.Int64("seed", 42, "rng seed, for reproducible rate values")
	flag.Parse()

	width := len(fmt.Sprintf("%d", *districtsPerCity))
	if width < 4 {
		width = 4
	}

	f := excelize.NewFile()
	defer f.Close()

	if err := writeCityRateSheet(f); err != nil {
		log.Fatalf("writing city_rate sheet: %v", err)
	}
	rows, err := writeDistrictRateSheet(f, *districtsPerCity, width, *seed)
	if err != nil {
		log.Fatalf("writing district_rate sheet: %v", err)
	}

	if err := f.SaveAs(*out); err != nil {
		log.Fatalf("saving %s: %v", *out, err)
	}
	fmt.Printf("wrote %d district_rate rows (+ 8 city_rate rows) to %s\n", rows, *out)
}

// writeCityRateSheet writes the same fixed 8-row demo data used throughout
// this project (2 routes x 4 weight tiers), so every generated file is a
// complete, realistic two-sheet upload.
func writeCityRateSheet(f *excelize.File) error {
	f.SetSheetName("Sheet1", "city_rate")
	header := []any{"origin", "destination", "service", "product", "weight_start", "weight_end",
		"rate_type", "range_type", "publish_rate", "shipping_surcharge", "doc_surcharge"}
	if err := f.SetSheetRow("city_rate", "A1", &header); err != nil {
		return err
	}
	data := [][]any{
		{"CGK", "CGK", "package", "REGPACK", 1, 10, "per_kg", "chargeable_weight", 3000, 2000, 0},
		{"CGK", "CGK", "package", "REGPACK", 11, 20, "per_kg", "chargeable_weight", 5000, 3000, 0},
		{"CGK", "CGK", "package", "REGPACK", 21, 50, "per_kg", "chargeable_weight", 8000, 4000, 0},
		{"CGK", "CGK", "package", "REGPACK", 51, 1000, "per_kg", "chargeable_weight", 10000, 5000, 0},
		{"CGK", "JOG", "package", "REGPACK", 1, 10, "per_kg", "chargeable_weight", 4000, 3000, 0},
		{"CGK", "JOG", "package", "REGPACK", 11, 20, "per_kg", "chargeable_weight", 8000, 4000, 0},
		{"CGK", "JOG", "package", "REGPACK", 21, 50, "per_kg", "chargeable_weight", 10000, 6000, 0},
		{"CGK", "JOG", "package", "REGPACK", 51, 1000, "per_kg", "chargeable_weight", 15000, 8000, 0},
	}
	for i, row := range data {
		cell, _ := excelize.CoordinatesToCellName(1, i+2)
		if err := f.SetSheetRow("city_rate", cell, &row); err != nil {
			return err
		}
	}
	return nil
}

// writeDistrictRateSheet uses excelize's StreamWriter, since a plain
// SetCellValue-per-cell approach doesn't scale to a million rows -- the
// same "don't hold more than you need in memory" principle applied
// earlier to reading large uploads applies to generating them too.
func writeDistrictRateSheet(f *excelize.File, districtsPerCity, width int, seed int64) (int, error) {
	f.NewSheet("district_rate")
	sw, err := f.NewStreamWriter("district_rate")
	if err != nil {
		return 0, err
	}

	header := []any{"district_code", "service", "product", "weight_start", "weight_end",
		"rate_type", "range_type", "rate_origin", "rate_destination"}
	if err := sw.SetRow("A1", header); err != nil {
		return 0, err
	}

	rng := rand.New(rand.NewSource(seed))
	bases := []float64{500, 1000, 1500, 2000}

	rowNum := 2
	for _, city := range cities {
		for n := 1; n <= districtsPerCity; n++ {
			code := districtCode(city, n, width)
			base := bases[rng.Intn(len(bases))]
			for i, tier := range weightTiers {
				rateOrigin := base * float64(i+1)
				rateDestination := rateOrigin + base
				row := []any{code, "package", "REGPACK", tier[0], tier[1], "per_kg", "chargeable_weight", rateOrigin, rateDestination}
				cell, _ := excelize.CoordinatesToCellName(1, rowNum)
				if err := sw.SetRow(cell, row); err != nil {
					return 0, err
				}
				rowNum++
			}
		}
	}
	if err := sw.Flush(); err != nil {
		return 0, err
	}
	return rowNum - 2, nil
}
