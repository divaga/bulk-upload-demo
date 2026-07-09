package engine

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"bulkupload/internal/jobs"
	"bulkupload/internal/xlsxparse"
)

type cityInfo struct{ countryID int64 }
type districtInfo struct{ cityCode string }

type masterData struct {
	cities    map[string]cityInfo
	districts map[string]districtInfo
	products  map[string]bool
}

type districtGroupKey struct {
	districtCode, product, service string
}

// RunV2 executes the optimized pipeline from BulkUpload_Optimization_Proposal.docx:
// preload master data (3 queries total), group rows by route/district, a
// fixed pool of worker goroutines (stable worker IDs, matching Python's
// thread-pool design) drains the group list, each group is one short
// transaction with a single batched multi-row INSERT per detail table, and
// progress is tracked per-worker in job_worker_progress -- no worker ever
// touches `bulk` or `rate_version`.
func RunV2(db *sql.DB, job *jobs.Job, parsed *xlsxparse.ParsedUpload, opts RunOptions) error {
	db.SetMaxOpenConns(opts.Workers + 2)

	job.SetStatusRunning()
	job.StartPhase("setup+preload+group")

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

	md, err := preloadMasterData(db) // exactly 3 SELECTs
	if err != nil {
		job.Finish(jobs.StatusFailed)
		return fmt.Errorf("preloading master data: %w", err)
	}

	currency := "IDR"
	if len(parsed.CityRows) > 0 {
		if c, ok := md.cities[parsed.CityRows[0].Origin]; ok {
			var cur string
			if err := db.QueryRow("SELECT currency FROM country WHERE id = ?", c.countryID).Scan(&cur); err == nil {
				currency = cur
			}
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

	progressPlaceholders := make([]string, opts.Workers)
	progressArgs := make([]any, 0, opts.Workers*2)
	for w := 1; w <= opts.Workers; w++ {
		progressPlaceholders[w-1] = "(?, ?, 0)"
		progressArgs = append(progressArgs, bulkID, w)
	}
	if _, err = db.Exec(
		"INSERT INTO job_worker_progress (job_id, worker_id, rows_done) VALUES "+strings.Join(progressPlaceholders, ","),
		progressArgs...,
	); err != nil {
		job.Finish(jobs.StatusFailed)
		return fmt.Errorf("initializing job_worker_progress: %w", err)
	}

	cityGroups := groupCityRows(parsed.CityRows)
	districtGroups := groupDistrictRows(parsed.DistrictRows)

	job.StartPhase("parallel workers")

	processed, allErrors := runWorkerPool(db, cityGroups, districtGroups, md, opts, bulkID)
	job.SetProgress(processed)
	for _, e := range allErrors {
		job.AddError(e)
	}

	job.StartPhase("finalize")

	errorCount := len(allErrors)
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
		b, _ := json.Marshal(allErrors)
		errorLog = string(b)
	}

	tx, err := db.Begin()
	if err != nil {
		job.Finish(jobs.StatusFailed)
		return fmt.Errorf("beginning finalize transaction: %w", err)
	}
	if _, err := tx.Exec(
		`UPDATE rate_version
		 SET total_city_rate = (SELECT COUNT(*) FROM city_rate WHERE city_rate_version = ?),
		     total_district_rate = (SELECT COUNT(*) FROM district_rate WHERE district_rate_version = ?)
		 WHERE rate_version_id = ?`,
		opts.VersionName, opts.VersionName, rateVersionID,
	); err != nil {
		tx.Rollback()
		job.Finish(jobs.StatusFailed)
		return fmt.Errorf("updating rate_version totals: %w", err)
	}
	if _, err := tx.Exec(
		`UPDATE bulk
		 SET status = ?,
		     total_data_processed = (SELECT SUM(rows_done) FROM job_worker_progress WHERE job_id = ?),
		     error_log = ?
		 WHERE id = ?`,
		status, bulkID, errorLog, bulkID,
	); err != nil {
		tx.Rollback()
		job.Finish(jobs.StatusFailed)
		return fmt.Errorf("updating bulk status: %w", err)
	}
	if _, err := tx.Exec("DELETE FROM job_worker_progress WHERE job_id = ?", bulkID); err != nil {
		tx.Rollback()
		job.Finish(jobs.StatusFailed)
		return fmt.Errorf("cleaning up job_worker_progress: %w", err)
	}
	if err := tx.Commit(); err != nil {
		job.Finish(jobs.StatusFailed)
		return fmt.Errorf("committing finalize transaction: %w", err)
	}

	var totalCityRate, totalDistrictRate, cityRateDetailCount, districtRateDetailCount int
	db.QueryRow("SELECT total_city_rate, total_district_rate FROM rate_version WHERE rate_version_id = ?", rateVersionID).
		Scan(&totalCityRate, &totalDistrictRate)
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

func preloadMasterData(db *sql.DB) (*masterData, error) {
	md := &masterData{
		cities:    map[string]cityInfo{},
		districts: map[string]districtInfo{},
		products:  map[string]bool{},
	}

	rows, err := db.Query("SELECT code, country_id FROM city")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var code string
		var countryID int64
		if err := rows.Scan(&code, &countryID); err != nil {
			rows.Close()
			return nil, err
		}
		md.cities[code] = cityInfo{countryID: countryID}
	}
	rows.Close()

	rows, err = db.Query(`SELECT d.code, c.code FROM district d JOIN city c ON c.id = d.city_id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var code, cityCode string
		if err := rows.Scan(&code, &cityCode); err != nil {
			rows.Close()
			return nil, err
		}
		md.districts[code] = districtInfo{cityCode: cityCode}
	}
	rows.Close()

	rows, err = db.Query("SELECT product_type_code FROM product_type")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var code string
		if err := rows.Scan(&code); err != nil {
			rows.Close()
			return nil, err
		}
		md.products[code] = true
	}
	rows.Close()

	return md, nil
}

func groupCityRows(rows []xlsxparse.CityRateRow) map[groupKey][]xlsxparse.CityRateRow {
	groups := map[groupKey][]xlsxparse.CityRateRow{}
	for _, r := range rows {
		key := groupKey{r.Origin, r.Destination, r.Product, r.Service}
		groups[key] = append(groups[key], r)
	}
	return groups
}

func groupDistrictRows(rows []xlsxparse.DistrictRateRow) map[districtGroupKey][]xlsxparse.DistrictRateRow {
	groups := map[districtGroupKey][]xlsxparse.DistrictRateRow{}
	for _, r := range rows {
		key := districtGroupKey{r.DistrictCode, r.Product, r.Service}
		groups[key] = append(groups[key], r)
	}
	return groups
}

type task struct {
	kind         string // "city" | "district"
	cityKey      groupKey
	cityRows     []xlsxparse.CityRateRow
	districtKey  districtGroupKey
	districtRows []xlsxparse.DistrictRateRow
}

type groupResult struct {
	rowsOK int
	errors []jobs.ErrorRecord
}

// runWorkerPool starts opts.Workers long-lived goroutines (stable
// worker IDs 1..N, mirroring the Python ThreadPoolExecutor design so each
// has its own job_worker_progress row) that drain a shared task channel.
func runWorkerPool(db *sql.DB, cityGroups map[groupKey][]xlsxparse.CityRateRow,
	districtGroups map[districtGroupKey][]xlsxparse.DistrictRateRow, md *masterData, opts RunOptions, bulkID int64) (int, []jobs.ErrorRecord) {

	tasksCh := make(chan task, len(cityGroups)+len(districtGroups))
	for k, rows := range cityGroups {
		tasksCh <- task{kind: "city", cityKey: k, cityRows: rows}
	}
	for k, rows := range districtGroups {
		tasksCh <- task{kind: "district", districtKey: k, districtRows: rows}
	}
	close(tasksCh)

	resultsCh := make(chan groupResult, len(cityGroups)+len(districtGroups))
	var wg sync.WaitGroup
	for workerID := 1; workerID <= opts.Workers; workerID++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for t := range tasksCh {
				if t.kind == "city" {
					rowsOK, errs := processCityGroup(db, t.cityKey, t.cityRows, md, opts, bulkID, workerID)
					resultsCh <- groupResult{rowsOK, errs}
				} else {
					rowsOK, errs := processDistrictGroup(db, t.districtKey, t.districtRows, md, opts, bulkID, workerID)
					resultsCh <- groupResult{rowsOK, errs}
				}
			}
		}(workerID)
	}
	wg.Wait()
	close(resultsCh)

	processed := 0
	var allErrors []jobs.ErrorRecord
	for r := range resultsCh {
		processed += r.rowsOK
		allErrors = append(allErrors, r.errors...)
	}
	return processed, allErrors
}

func processCityGroup(db *sql.DB, key groupKey, rows []xlsxparse.CityRateRow, md *masterData, opts RunOptions, bulkID int64, workerID int) (int, []jobs.ErrorRecord) {
	label := fmt.Sprintf("%s-%s", key.origin, key.destination)
	var errs []jobs.ErrorRecord
	if _, ok := md.cities[key.origin]; !ok {
		errs = append(errs, jobs.ErrorRecord{Sheet: "city_rate", Row: 0, Error: fmt.Sprintf("unknown origin city code %s [%s]", key.origin, label)})
	}
	if _, ok := md.cities[key.destination]; !ok {
		errs = append(errs, jobs.ErrorRecord{Sheet: "city_rate", Row: 0, Error: fmt.Sprintf("unknown destination city code %s [%s]", key.destination, label)})
	}
	if !md.products[key.product] {
		errs = append(errs, jobs.ErrorRecord{Sheet: "city_rate", Row: 0, Error: fmt.Sprintf("unknown product type %s [%s]", key.product, label)})
	}
	if len(errs) > 0 {
		return 0, errs
	}

	tx, err := db.Begin()
	if err != nil {
		return 0, []jobs.ErrorRecord{{Sheet: "city_rate", Row: 0, Error: fmt.Sprintf("[%s] %v", label, err)}}
	}
	defer tx.Rollback()

	var cityRateID int64
	err = tx.QueryRow(
		`SELECT city_rate_id FROM city_rate
		 WHERE city_rate_origin_id=? AND city_rate_destination_id=? AND city_rate_version=?
		   AND city_rate_product_type=? AND city_rate_service_type=?`,
		key.origin, key.destination, opts.VersionName, key.product, key.service,
	).Scan(&cityRateID)
	if err == sql.ErrNoRows {
		res, err2 := tx.Exec(
			`INSERT INTO city_rate (
				city_rate_origin_id, city_rate_destination_id, city_rate_version,
				city_rate_product_type, city_rate_service_type,
				city_rate_start_date, city_rate_end_date,
				city_rate_created_at, city_rate_updated_at,
				city_rate_created_by, city_rate_updated_by
			 ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			key.origin, key.destination, opts.VersionName, key.product, key.service,
			opts.StartDate, opts.EndDate, nowStr(), nowStr(), opts.AccountID, opts.AccountID,
		)
		if err2 != nil {
			return 0, []jobs.ErrorRecord{{Sheet: "city_rate", Row: 0, Error: fmt.Sprintf("[%s] %v", label, err2)}}
		}
		cityRateID, _ = res.LastInsertId()
	} else if err != nil {
		return 0, []jobs.ErrorRecord{{Sheet: "city_rate", Row: 0, Error: fmt.Sprintf("[%s] %v", label, err)}}
	}

	placeholders := make([]string, len(rows))
	args := make([]any, 0, len(rows)*10)
	for i, r := range rows {
		placeholders[i] = "(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)"
		args = append(args, cityRateID, r.RateType, r.RangeType, r.WeightStart, r.WeightEnd,
			r.PublishRate, r.ShippingSurcharge, r.DocSurcharge, nowStr(), nowStr())
	}
	query := `INSERT INTO city_rate_detail (
		city_rate_id, city_rate_detail_type, city_rate_detail_range_type,
		city_rate_detail_start, city_rate_detail_end,
		city_rate_detail_publish_rate, city_rate_detail_shipping_surcharge_rate,
		city_rate_detail_document_surcharge_rate,
		city_rate_detail_created_at, city_rate_detail_updated_at
	) VALUES ` + strings.Join(placeholders, ",")
	if _, err := tx.Exec(query, args...); err != nil {
		return 0, []jobs.ErrorRecord{{Sheet: "city_rate", Row: 0, Error: fmt.Sprintf("[%s] %v", label, err)}}
	}

	if _, err := tx.Exec(
		"UPDATE job_worker_progress SET rows_done = rows_done + ? WHERE job_id=? AND worker_id=?",
		len(rows), bulkID, workerID,
	); err != nil {
		return 0, []jobs.ErrorRecord{{Sheet: "city_rate", Row: 0, Error: fmt.Sprintf("[%s] %v", label, err)}}
	}

	if err := tx.Commit(); err != nil {
		return 0, []jobs.ErrorRecord{{Sheet: "city_rate", Row: 0, Error: fmt.Sprintf("[%s] %v", label, err)}}
	}
	return len(rows), nil
}

func processDistrictGroup(db *sql.DB, key districtGroupKey, rows []xlsxparse.DistrictRateRow, md *masterData, opts RunOptions, bulkID int64, workerID int) (int, []jobs.ErrorRecord) {
	district, ok := md.districts[key.districtCode]
	var errs []jobs.ErrorRecord
	if !ok {
		errs = append(errs, jobs.ErrorRecord{Sheet: "district_rate", Row: 0, Error: fmt.Sprintf("unknown district code %s", key.districtCode)})
	}
	if !md.products[key.product] {
		errs = append(errs, jobs.ErrorRecord{Sheet: "district_rate", Row: 0, Error: fmt.Sprintf("unknown product type %s [%s]", key.product, key.districtCode)})
	}
	if len(errs) > 0 {
		return 0, errs
	}
	cityCode := district.cityCode

	tx, err := db.Begin()
	if err != nil {
		return 0, []jobs.ErrorRecord{{Sheet: "district_rate", Row: 0, Error: fmt.Sprintf("[%s] %v", key.districtCode, err)}}
	}
	defer tx.Rollback()

	upsertHeader := func(origin, destination string) (int64, error) {
		var id int64
		err := tx.QueryRow(
			`SELECT district_rate_id FROM district_rate
			 WHERE district_rate_origin_id=? AND district_rate_destination_id=? AND district_rate_version=?
			   AND district_rate_product_type=? AND district_rate_service_type=?`,
			origin, destination, opts.VersionName, key.product, key.service,
		).Scan(&id)
		if err == nil {
			return id, nil
		}
		if err != sql.ErrNoRows {
			return 0, err
		}
		res, err := tx.Exec(
			`INSERT INTO district_rate (
				district_rate_origin_id, district_rate_destination_id,
				district_rate_version, district_rate_service_type, district_rate_product_type,
				district_rate_start_date, district_rate_end_date,
				district_rate_created_at, district_rate_updated_at,
				district_rate_created_by, district_rate_updated_by
			 ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			origin, destination, opts.VersionName, key.service, key.product,
			opts.StartDate, opts.EndDate, nowStr(), nowStr(), opts.AccountID, opts.AccountID,
		)
		if err != nil {
			return 0, err
		}
		id, _ = res.LastInsertId()
		return id, nil
	}

	insertDetails := func(districtRateID int64, useDestination bool) error {
		placeholders := make([]string, len(rows))
		args := make([]any, 0, len(rows)*8)
		for i, r := range rows {
			rateValue := r.RateOrigin
			if useDestination {
				rateValue = r.RateDestination
			}
			placeholders[i] = "(?, ?, ?, ?, ?, ?, ?, ?)"
			args = append(args, districtRateID, r.RateType, r.RangeType, r.WeightStart, r.WeightEnd, rateValue, nowStr(), nowStr())
		}
		query := `INSERT INTO district_rate_detail (
			district_rate_id, district_rate_detail_type, district_rate_detail_range_type,
			district_rate_detail_start, district_rate_detail_end, district_rate_detail_rate,
			district_rate_detail_created_at, district_rate_detail_updated_at
		) VALUES ` + strings.Join(placeholders, ",")
		_, err := tx.Exec(query, args...)
		return err
	}

	cityToDistrictID, err := upsertHeader(cityCode, key.districtCode)
	if err != nil {
		return 0, []jobs.ErrorRecord{{Sheet: "district_rate", Row: 0, Error: fmt.Sprintf("[%s] %v", key.districtCode, err)}}
	}
	if err := insertDetails(cityToDistrictID, true); err != nil {
		return 0, []jobs.ErrorRecord{{Sheet: "district_rate", Row: 0, Error: fmt.Sprintf("[%s] %v", key.districtCode, err)}}
	}

	districtToCityID, err := upsertHeader(key.districtCode, cityCode)
	if err != nil {
		return 0, []jobs.ErrorRecord{{Sheet: "district_rate", Row: 0, Error: fmt.Sprintf("[%s] %v", key.districtCode, err)}}
	}
	if err := insertDetails(districtToCityID, false); err != nil {
		return 0, []jobs.ErrorRecord{{Sheet: "district_rate", Row: 0, Error: fmt.Sprintf("[%s] %v", key.districtCode, err)}}
	}

	if _, err := tx.Exec(
		"UPDATE job_worker_progress SET rows_done = rows_done + ? WHERE job_id=? AND worker_id=?",
		len(rows), bulkID, workerID,
	); err != nil {
		return 0, []jobs.ErrorRecord{{Sheet: "district_rate", Row: 0, Error: fmt.Sprintf("[%s] %v", key.districtCode, err)}}
	}

	if err := tx.Commit(); err != nil {
		return 0, []jobs.ErrorRecord{{Sheet: "district_rate", Row: 0, Error: fmt.Sprintf("[%s] %v", key.districtCode, err)}}
	}
	return len(rows), nil
}
