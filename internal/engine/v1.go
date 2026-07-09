package engine

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"bulkupload/internal/jobs"
	"bulkupload/internal/xlsxparse"
)

// RunV1 executes the sequential/baseline pipeline: per-row SELECT/INSERT,
// autocommit (Go's database/sql default -- each Exec is its own committed
// statement unless wrapped in an explicit Begin/Commit), so there is no
// risk of the multi-hour-transaction TTL problem the Python version had to
// be fixed for after the fact.
func RunV1(db *sql.DB, job *jobs.Job, parsed *xlsxparse.ParsedUpload, opts RunOptions) error {
	job.SetStatusRunning()
	job.StartPhase("setup")

	var existingID int64
	err := db.QueryRow("SELECT rate_version_id FROM rate_version WHERE rate_version_name = ?", opts.VersionName).Scan(&existingID)
	if err == nil {
		job.Finish(jobs.StatusFailed)
		return fmt.Errorf("rate_version %q already exists (id=%d)", opts.VersionName, existingID)
	} else if err != sql.ErrNoRows {
		job.Finish(jobs.StatusFailed)
		return fmt.Errorf("checking rate_version: %w", err)
	}

	totalData := len(parsed.CityRows) + len(parsed.DistrictRows)
	job.SetTotal(totalData)

	metaJSON, _ := json.Marshal(map[string]string{"rate_version_name": opts.VersionName})
	res, err := db.Exec(
		`INSERT INTO bulk (activity_name, archive_type, archive_file, status, total_data, total_data_processed, meta, created_by, created_at)
		 VALUES (?, ?, ?, 'uploading', ?, 0, ?, ?, ?)`,
		opts.ActivityName, opts.ArchiveType, opts.archiveFileName(), totalData, string(metaJSON), opts.AccountID, nowStr(),
	)
	if err != nil {
		job.Finish(jobs.StatusFailed)
		return fmt.Errorf("inserting bulk record: %w", err)
	}
	bulkID, _ := res.LastInsertId()

	currency := "IDR"
	if len(parsed.CityRows) > 0 {
		if c, err := lookupCurrency(db, parsed.CityRows[0].Origin); err == nil {
			currency = c
		}
	}

	res, err = db.Exec(
		`INSERT INTO rate_version (
			rate_version_name, rate_version_start_date, rate_version_end_date,
			rate_version_created_at, rate_version_updated_at,
			rate_version_created_by, rate_version_updated_by,
			rate_version_bulk_id, rate_version_type, rate_version_status, rate_version_currency
		 ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'base', 'draft', ?)`,
		opts.VersionName, opts.StartDate, opts.EndDate, nowStr(), nowStr(),
		opts.AccountID, opts.AccountID, bulkID, currency,
	)
	if err != nil {
		job.Finish(jobs.StatusFailed)
		return fmt.Errorf("inserting rate_version: %w", err)
	}
	rateVersionID, _ := res.LastInsertId()

	if _, err = db.Exec(
		"INSERT INTO activity_log (account_id, action, created_at) VALUES (?, ?, ?)",
		opts.AccountID, fmt.Sprintf("bulk_upload_created:%s", opts.VersionName), nowStr(),
	); err != nil {
		job.Finish(jobs.StatusFailed)
		return fmt.Errorf("inserting activity_log: %w", err)
	}

	job.StartPhase("processing")

	cityHeaderCache := map[groupKey]int64{}
	processed := 0
	var cityErrors, districtErrors int

	for i, row := range parsed.CityRows {
		ok, err := processCityRowV1(db, cityHeaderCache, row, opts, bulkID)
		if err != nil {
			job.Finish(jobs.StatusFailed)
			return fmt.Errorf("city_rate row %d: %w", i+1, err)
		}
		if !ok.valid {
			job.AddError(jobs.ErrorRecord{Sheet: "city_rate", Row: i + 1, Error: ok.reason})
			cityErrors++
			continue
		}
		processed++
		job.SetProgress(processed)
		if processed%100 == 0 {
			db.Exec("UPDATE bulk SET total_data_processed=? WHERE id=?", processed, bulkID)
		}
	}

	districtHeaderCache := map[groupKey]int64{}
	for i, row := range parsed.DistrictRows {
		ok, err := processDistrictRowV1(db, districtHeaderCache, row, opts, bulkID)
		if err != nil {
			job.Finish(jobs.StatusFailed)
			return fmt.Errorf("district_rate row %d: %w", i+1, err)
		}
		if !ok.valid {
			job.AddError(jobs.ErrorRecord{Sheet: "district_rate", Row: i + 1, Error: ok.reason})
			districtErrors++
			continue
		}
		processed++
		job.SetProgress(processed)
		if processed%100 == 0 {
			db.Exec("UPDATE bulk SET total_data_processed=? WHERE id=?", processed, bulkID)
		}
	}
	db.Exec("UPDATE bulk SET total_data_processed=? WHERE id=?", processed, bulkID)

	job.StartPhase("finalize")

	var totalCityRate, totalDistrictRate int
	db.QueryRow("SELECT COUNT(*) FROM city_rate WHERE city_rate_version = ?", opts.VersionName).Scan(&totalCityRate)
	db.QueryRow("SELECT COUNT(*) FROM district_rate WHERE district_rate_version = ?", opts.VersionName).Scan(&totalDistrictRate)
	db.Exec("UPDATE rate_version SET total_city_rate=?, total_district_rate=? WHERE rate_version_id=?",
		totalCityRate, totalDistrictRate, rateVersionID)

	errorCount := cityErrors + districtErrors
	status := jobs.StatusSuccess
	if errorCount > 0 {
		if processed == 0 {
			status = jobs.StatusFailed
		} else {
			status = jobs.StatusSuccessWithErrors
		}
	}

	var errorLog any
	if errorCount > 0 {
		b, _ := json.Marshal(job.Snapshot().Errors)
		errorLog = string(b)
	}
	db.Exec("UPDATE bulk SET status=?, total_data_processed=?, error_log=? WHERE id=?",
		status, processed, errorLog, bulkID)

	var cityRateDetailCount, districtRateDetailCount int
	db.QueryRow(`SELECT COUNT(*) FROM city_rate_detail d JOIN city_rate t ON t.city_rate_id = d.city_rate_id
	             WHERE t.city_rate_version = ?`, opts.VersionName).Scan(&cityRateDetailCount)
	db.QueryRow(`SELECT COUNT(*) FROM district_rate_detail d JOIN district_rate t ON t.district_rate_id = d.district_rate_id
	             WHERE t.district_rate_version = ?`, opts.VersionName).Scan(&districtRateDetailCount)

	job.SetCounts(jobs.Counts{
		CityRateHeaders:     totalCityRate,
		CityRateDetail:      cityRateDetailCount,
		DistrictRateHeaders: totalDistrictRate,
		DistrictRateDetail:  districtRateDetailCount,
	})
	job.Finish(status)
	return nil
}

func lookupCurrency(db *sql.DB, cityCode string) (string, error) {
	var countryID int64
	if err := db.QueryRow("SELECT country_id FROM city WHERE code = ?", cityCode).Scan(&countryID); err != nil {
		return "", err
	}
	var currency string
	if err := db.QueryRow("SELECT currency FROM country WHERE id = ?", countryID).Scan(&currency); err != nil {
		return "", err
	}
	return currency, nil
}

type rowResult struct {
	valid  bool
	reason string
}

func processCityRowV1(db *sql.DB, cache map[groupKey]int64, row xlsxparse.CityRateRow, opts RunOptions, bulkID int64) (rowResult, error) {
	var exists int
	if err := db.QueryRow("SELECT 1 FROM city WHERE code = ?", row.Origin).Scan(&exists); err == sql.ErrNoRows {
		return rowResult{false, fmt.Sprintf("unknown origin city code %s", row.Origin)}, nil
	} else if err != nil {
		return rowResult{}, err
	}
	if err := db.QueryRow("SELECT 1 FROM city WHERE code = ?", row.Destination).Scan(&exists); err == sql.ErrNoRows {
		return rowResult{false, fmt.Sprintf("unknown destination city code %s", row.Destination)}, nil
	} else if err != nil {
		return rowResult{}, err
	}
	if err := db.QueryRow("SELECT 1 FROM product_type WHERE product_type_code = ?", row.Product).Scan(&exists); err == sql.ErrNoRows {
		return rowResult{false, fmt.Sprintf("unknown product type %s", row.Product)}, nil
	} else if err != nil {
		return rowResult{}, err
	}

	cityRateID, err := getOrCreateCityRate(db, cache, row.Origin, row.Destination, row.Product, row.Service, opts)
	if err != nil {
		return rowResult{}, err
	}

	_, err = db.Exec(
		`INSERT INTO city_rate_detail (
			city_rate_id, city_rate_detail_type, city_rate_detail_range_type,
			city_rate_detail_start, city_rate_detail_end,
			city_rate_detail_publish_rate, city_rate_detail_shipping_surcharge_rate,
			city_rate_detail_document_surcharge_rate,
			city_rate_detail_created_at, city_rate_detail_updated_at
		 ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		cityRateID, row.RateType, row.RangeType, row.WeightStart, row.WeightEnd,
		row.PublishRate, row.ShippingSurcharge, row.DocSurcharge, nowStr(), nowStr(),
	)
	if err != nil {
		return rowResult{}, err
	}
	return rowResult{valid: true}, nil
}

func getOrCreateCityRate(db *sql.DB, cache map[groupKey]int64, origin, destination, product, service string, opts RunOptions) (int64, error) {
	key := groupKey{origin, destination, product, service}
	if id, ok := cache[key]; ok {
		return id, nil
	}
	var id int64
	err := db.QueryRow(
		`SELECT city_rate_id FROM city_rate
		 WHERE city_rate_origin_id=? AND city_rate_destination_id=? AND city_rate_version=?
		   AND city_rate_product_type=? AND city_rate_service_type=?`,
		origin, destination, opts.VersionName, product, service,
	).Scan(&id)
	if err == nil {
		cache[key] = id
		return id, nil
	}
	if err != sql.ErrNoRows {
		return 0, err
	}
	res, err := db.Exec(
		`INSERT INTO city_rate (
			city_rate_origin_id, city_rate_destination_id, city_rate_version,
			city_rate_product_type, city_rate_service_type,
			city_rate_start_date, city_rate_end_date,
			city_rate_created_at, city_rate_updated_at,
			city_rate_created_by, city_rate_updated_by
		 ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		origin, destination, opts.VersionName, product, service,
		opts.StartDate, opts.EndDate, nowStr(), nowStr(), opts.AccountID, opts.AccountID,
	)
	if err != nil {
		return 0, err
	}
	id, _ = res.LastInsertId()
	cache[key] = id
	return id, nil
}

func processDistrictRowV1(db *sql.DB, cache map[groupKey]int64, row xlsxparse.DistrictRateRow, opts RunOptions, bulkID int64) (rowResult, error) {
	var cityCode string
	err := db.QueryRow(
		`SELECT city.code FROM district JOIN city ON city.id = district.city_id WHERE district.code = ?`,
		row.DistrictCode,
	).Scan(&cityCode)
	if err == sql.ErrNoRows {
		return rowResult{false, fmt.Sprintf("unknown district code %s", row.DistrictCode)}, nil
	} else if err != nil {
		return rowResult{}, err
	}

	var exists int
	if err := db.QueryRow("SELECT 1 FROM product_type WHERE product_type_code = ?", row.Product).Scan(&exists); err == sql.ErrNoRows {
		return rowResult{false, fmt.Sprintf("unknown product type %s", row.Product)}, nil
	} else if err != nil {
		return rowResult{}, err
	}

	// city -> district uses rate_destination; district -> city uses rate_origin
	directions := []struct {
		origin, destination string
		rateValue            float64
	}{
		{cityCode, row.DistrictCode, row.RateDestination},
		{row.DistrictCode, cityCode, row.RateOrigin},
	}
	for _, d := range directions {
		districtRateID, err := getOrCreateDistrictRate(db, cache, d.origin, d.destination, row.Product, row.Service, opts)
		if err != nil {
			return rowResult{}, err
		}
		_, err = db.Exec(
			`INSERT INTO district_rate_detail (
				district_rate_id, district_rate_detail_type, district_rate_detail_range_type,
				district_rate_detail_start, district_rate_detail_end, district_rate_detail_rate,
				district_rate_detail_created_at, district_rate_detail_updated_at
			 ) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			districtRateID, row.RateType, row.RangeType, row.WeightStart, row.WeightEnd, d.rateValue, nowStr(), nowStr(),
		)
		if err != nil {
			return rowResult{}, err
		}
	}
	return rowResult{valid: true}, nil
}

func getOrCreateDistrictRate(db *sql.DB, cache map[groupKey]int64, origin, destination, product, service string, opts RunOptions) (int64, error) {
	key := groupKey{origin, destination, product, service}
	if id, ok := cache[key]; ok {
		return id, nil
	}
	var id int64
	err := db.QueryRow(
		`SELECT district_rate_id FROM district_rate
		 WHERE district_rate_origin_id=? AND district_rate_destination_id=? AND district_rate_version=?
		   AND district_rate_product_type=? AND district_rate_service_type=?`,
		origin, destination, opts.VersionName, product, service,
	).Scan(&id)
	if err == nil {
		cache[key] = id
		return id, nil
	}
	if err != sql.ErrNoRows {
		return 0, err
	}
	res, err := db.Exec(
		`INSERT INTO district_rate (
			district_rate_origin_id, district_rate_destination_id,
			district_rate_version, district_rate_service_type, district_rate_product_type,
			district_rate_start_date, district_rate_end_date,
			district_rate_created_at, district_rate_updated_at,
			district_rate_created_by, district_rate_updated_by
		 ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		origin, destination, opts.VersionName, service, product,
		opts.StartDate, opts.EndDate, nowStr(), nowStr(), opts.AccountID, opts.AccountID,
	)
	if err != nil {
		return 0, err
	}
	id, _ = res.LastInsertId()
	cache[key] = id
	return id, nil
}
