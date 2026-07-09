package dbconn

import (
	"database/sql"
	"fmt"
)

const insertChunkSize = 5000 // keep multi-row INSERTs well under TiDB's max_allowed_packet

type cityFixture struct {
	Code, Name, Timezone string
}

// city.timezone is varchar(10) in production, so these use the short
// WIB/WITA abbreviations rather than IANA zone names (e.g. "Asia/Jakarta"
// is 12 chars -- too long for the column; this bit us once already).
var cities = []cityFixture{
	{"CGK", "Jakarta", "WIB"},
	{"JOG", "Yogyakarta", "WIB"},
	{"DPS", "Denpasar", "WITA"},
	{"SUB", "Surabaya", "WIB"},
	{"BDO", "Bandung", "WIB"},
}

type demoDistrictFixture struct {
	Code, Name, CityCode string
}

// The 3 districts from the original PRD walkthrough (DKI00102, DKI17 under
// Jakarta; DIY4 under Yogyakarta), so the small demo run reproduces the
// PRD's expected counts exactly.
var demoDistricts = []demoDistrictFixture{
	{"DKI00102", "Jakarta Selatan - Kebayoran Baru", "CGK"},
	{"DKI17", "Jakarta Pusat - Menteng", "CGK"},
	{"DIY4", "Sleman", "JOG"},
}

type SeedResult struct {
	Cities         int
	Districts      int
	DemoDistricts  int
	LoadTest       int
	CSVRowsAt4Tier int
}

// SeedMasterData populates country/city/product_type/district. Assumes the
// schema was just (re)created, i.e. these tables are empty.
func SeedMasterData(db *sql.DB, districtsPerCity int) (*SeedResult, error) {
	if _, err := db.Exec(
		"INSERT INTO country (code, name, status, currency, created_by, updated_by) VALUES ('ID', 'Indonesia', 'active', 'IDR', 1, 1)",
	); err != nil {
		return nil, fmt.Errorf("seeding country: %w", err)
	}
	var countryID int64
	if err := db.QueryRow("SELECT id FROM country WHERE code = 'ID'").Scan(&countryID); err != nil {
		return nil, fmt.Errorf("reading country id: %w", err)
	}

	cityIDs := map[string]int64{}
	for _, c := range cities {
		res, err := db.Exec(
			"INSERT INTO city (code, name, is_active, timezone, country_id, created_by, updated_by) VALUES (?, ?, 'ACTIVE', ?, ?, 1, 1)",
			c.Code, c.Name, c.Timezone, countryID,
		)
		if err != nil {
			return nil, fmt.Errorf("seeding city %s: %w", c.Code, err)
		}
		id, _ := res.LastInsertId()
		cityIDs[c.Code] = id
	}

	if _, err := db.Exec(
		"INSERT INTO product_type (product_type_code, product_type_description, product_type_status, product_type_priority, created_by, updated_by) VALUES ('REGPACK', 'Regular Package', 'ACTIVE', 1, 1, 1)",
	); err != nil {
		return nil, fmt.Errorf("seeding product_type: %w", err)
	}

	for _, d := range demoDistricts {
		if _, err := db.Exec(
			"INSERT INTO district (code, name, type, city_id, status, created_by, updated_by) VALUES (?, ?, 'within-city', ?, 'ACTIVE', 1, 1)",
			d.Code, d.Name, cityIDs[d.CityCode],
		); err != nil {
			return nil, fmt.Errorf("seeding demo district %s: %w", d.Code, err)
		}
	}

	width := len(fmt.Sprintf("%d", districtsPerCity))
	if width < 4 {
		width = 4
	}

	type loadTestRow struct {
		code, name string
		cityID     int64
	}
	var rows []loadTestRow
	for _, c := range cities {
		for n := 1; n <= districtsPerCity; n++ {
			code := fmt.Sprintf("%sD%0*d", c.Code, width, n)
			name := fmt.Sprintf("%s Load-Test District %0*d", c.Code, width, n)
			rows = append(rows, loadTestRow{code, name, cityIDs[c.Code]})
		}
	}

	insertSQL := "INSERT INTO district (code, name, type, city_id, status, created_by, updated_by) VALUES "
	for start := 0; start < len(rows); start += insertChunkSize {
		end := start + insertChunkSize
		if end > len(rows) {
			end = len(rows)
		}
		chunk := rows[start:end]

		placeholders := make([]string, len(chunk))
		args := make([]any, 0, len(chunk)*3)
		for i, r := range chunk {
			placeholders[i] = "(?, ?, 'within-city', ?, 'ACTIVE', 1, 1)"
			args = append(args, r.code, r.name, r.cityID)
		}
		query := insertSQL + joinComma(placeholders)
		if _, err := db.Exec(query, args...); err != nil {
			return nil, fmt.Errorf("seeding load-test districts [%d:%d]: %w", start, end, err)
		}
	}

	return &SeedResult{
		Cities:         len(cities),
		Districts:      len(demoDistricts) + len(rows),
		DemoDistricts:  len(demoDistricts),
		LoadTest:       len(rows),
		CSVRowsAt4Tier: len(rows) * 4,
	}, nil
}

func joinComma(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += ","
		}
		out += p
	}
	return out
}
