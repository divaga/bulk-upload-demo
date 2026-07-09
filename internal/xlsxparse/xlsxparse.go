// Package xlsxparse reads an uploaded bulk-upload .xlsx (city_rate /
// district_rate sheets, matching the original PRD's template) into typed
// rows, streaming sheet-by-sheet so a large file doesn't need to be fully
// materialized before the first row is available.
package xlsxparse

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/xuri/excelize/v2"
)

const (
	SheetCityRate     = "city_rate"
	SheetDistrictRate = "district_rate"
)

type CityRateRow struct {
	Origin, Destination, Service, Product        string
	WeightStart, WeightEnd                       float64
	RateType, RangeType                          string
	PublishRate, ShippingSurcharge, DocSurcharge float64
}

type DistrictRateRow struct {
	DistrictCode, Service, Product string
	WeightStart, WeightEnd         float64
	RateType, RangeType            string
	RateOrigin, RateDestination    float64
}

type ParsedUpload struct {
	CityRows     []CityRateRow
	DistrictRows []DistrictRateRow
}

func Parse(r io.Reader) (*ParsedUpload, error) {
	f, err := excelize.OpenReader(r)
	if err != nil {
		return nil, fmt.Errorf("opening xlsx: %w", err)
	}
	defer f.Close()

	result := &ParsedUpload{}
	sheets := map[string]bool{}
	for _, s := range f.GetSheetList() {
		sheets[s] = true
	}

	if sheets[SheetCityRate] {
		rows, err := parseCityRate(f)
		if err != nil {
			return nil, fmt.Errorf("parsing %q sheet: %w", SheetCityRate, err)
		}
		result.CityRows = rows
	}
	if sheets[SheetDistrictRate] {
		rows, err := parseDistrictRate(f)
		if err != nil {
			return nil, fmt.Errorf("parsing %q sheet: %w", SheetDistrictRate, err)
		}
		result.DistrictRows = rows
	}

	if len(result.CityRows) == 0 && len(result.DistrictRows) == 0 {
		return nil, fmt.Errorf(
			"no data rows found -- expected a %q and/or %q sheet with a header row plus data",
			SheetCityRate, SheetDistrictRate,
		)
	}
	return result, nil
}

func headerIndex(header []string) map[string]int {
	idx := map[string]int{}
	for i, h := range header {
		idx[strings.TrimSpace(strings.ToLower(h))] = i
	}
	return idx
}

func cell(row []string, idx map[string]int, name string) string {
	i, ok := idx[name]
	if !ok || i >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[i])
}

func cellFloat(row []string, idx map[string]int, name string) (float64, error) {
	v := cell(row, idx, name)
	if v == "" {
		return 0, fmt.Errorf("missing value for column %q", name)
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid number %q for column %q", v, name)
	}
	return f, nil
}

func isBlankRow(row []string) bool {
	for _, c := range row {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

func parseCityRate(f *excelize.File) ([]CityRateRow, error) {
	rowsIter, err := f.Rows(SheetCityRate)
	if err != nil {
		return nil, err
	}
	defer rowsIter.Close()

	var idx map[string]int
	var out []CityRateRow
	lineNo := 0
	for rowsIter.Next() {
		lineNo++
		row, err := rowsIter.Columns()
		if err != nil {
			return nil, err
		}
		if lineNo == 1 {
			idx = headerIndex(row)
			continue
		}
		if isBlankRow(row) {
			continue
		}

		r := CityRateRow{
			Origin:      cell(row, idx, "origin"),
			Destination: cell(row, idx, "destination"),
			Service:     cell(row, idx, "service"),
			Product:     cell(row, idx, "product"),
			RateType:    cell(row, idx, "rate_type"),
			RangeType:   cell(row, idx, "range_type"),
		}
		var ferr error
		if r.WeightStart, ferr = cellFloat(row, idx, "weight_start"); ferr != nil {
			return nil, fmt.Errorf("row %d: %w", lineNo, ferr)
		}
		if r.WeightEnd, ferr = cellFloat(row, idx, "weight_end"); ferr != nil {
			return nil, fmt.Errorf("row %d: %w", lineNo, ferr)
		}
		if r.PublishRate, ferr = cellFloat(row, idx, "publish_rate"); ferr != nil {
			return nil, fmt.Errorf("row %d: %w", lineNo, ferr)
		}
		if r.ShippingSurcharge, ferr = cellFloat(row, idx, "shipping_surcharge"); ferr != nil {
			return nil, fmt.Errorf("row %d: %w", lineNo, ferr)
		}
		if r.DocSurcharge, ferr = cellFloat(row, idx, "doc_surcharge"); ferr != nil {
			return nil, fmt.Errorf("row %d: %w", lineNo, ferr)
		}
		out = append(out, r)
	}
	return out, nil
}

func parseDistrictRate(f *excelize.File) ([]DistrictRateRow, error) {
	rowsIter, err := f.Rows(SheetDistrictRate)
	if err != nil {
		return nil, err
	}
	defer rowsIter.Close()

	var idx map[string]int
	var out []DistrictRateRow
	lineNo := 0
	for rowsIter.Next() {
		lineNo++
		row, err := rowsIter.Columns()
		if err != nil {
			return nil, err
		}
		if lineNo == 1 {
			idx = headerIndex(row)
			continue
		}
		if isBlankRow(row) {
			continue
		}

		r := DistrictRateRow{
			DistrictCode: cell(row, idx, "district_code"),
			Service:      cell(row, idx, "service"),
			Product:      cell(row, idx, "product"),
			RateType:     cell(row, idx, "rate_type"),
			RangeType:    cell(row, idx, "range_type"),
		}
		var ferr error
		if r.WeightStart, ferr = cellFloat(row, idx, "weight_start"); ferr != nil {
			return nil, fmt.Errorf("row %d: %w", lineNo, ferr)
		}
		if r.WeightEnd, ferr = cellFloat(row, idx, "weight_end"); ferr != nil {
			return nil, fmt.Errorf("row %d: %w", lineNo, ferr)
		}
		if r.RateOrigin, ferr = cellFloat(row, idx, "rate_origin"); ferr != nil {
			return nil, fmt.Errorf("row %d: %w", lineNo, ferr)
		}
		if r.RateDestination, ferr = cellFloat(row, idx, "rate_destination"); ferr != nil {
			return nil, fmt.Errorf("row %d: %w", lineNo, ferr)
		}
		out = append(out, r)
	}
	return out, nil
}
