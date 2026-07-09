// Package schema embeds the verbatim production DDL used by both the v1
// and v2 demos (identical content to bulk_upload_tool/schema.sql and
// bulk_upload_tool_v2/schema.sql), so this Go build has no runtime
// dependency on those Python-tool directories.
package schema

import _ "embed"

//go:embed schema_v1.sql
var V1 string

//go:embed schema_v2.sql
var V2 string

// For engine string ("v1"/"v2").
func For(engine string) string {
	if engine == "v2" {
		return V2
	}
	return V1
}
