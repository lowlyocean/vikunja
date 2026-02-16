// Vikunja is a to-do list application to facilitate your life.
// Copyright 2018-present Vikunja and contributors. All rights reserved.
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.

package migration

import (
	"encoding/json"
	"strings"

	"src.techknowlogick.com/xormigrate"
	"xorm.io/xorm"
)

// isValidFilterJSON checks if a string is a valid JSON object that can be
// deserialized as a TaskCollection-like filter (i.e., a JSON object with a
// "filter" key).
func isValidFilterJSON(s string) bool {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "{") {
		return false
	}
	var obj struct {
		Filter string `json:"filter"`
	}
	return json.Unmarshal([]byte(s), &obj) == nil
}

// rawBucketConfig20260216 is used to flexibly parse bucket configuration
// entries where the filter field may be either a string or an object.
type rawBucketConfig20260216 struct {
	Title  string          `json:"title"`
	Filter json.RawMessage `json:"filter"`
}

// newBucketConfig20260216 is the correct format with filter as an object.
type newBucketConfig20260216 struct {
	Title  string                    `json:"title"`
	Filter *newBucketFilter20260216  `json:"filter"`
}

type newBucketFilter20260216 struct {
	Search             string   `json:"s,omitempty"`
	SortBy             []string `json:"sort_by,omitempty"`
	OrderBy            []string `json:"order_by,omitempty"`
	Filter             string   `json:"filter,omitempty"`
	FilterIncludeNulls bool     `json:"filter_include_nulls,omitempty"`
}

func init() {
	migrations = append(migrations, &xormigrate.Migration{
		ID:          "20260216000000",
		Description: "Robustly fix project_views filter and bucket_configuration format",
		Migrate: func(tx *xorm.Engine) error {
			// Part 1: Fix the filter column
			if err := fixProjectViewFilters(tx); err != nil {
				return err
			}

			// Part 2: Fix the bucket_configuration column
			return fixProjectViewBucketConfigurations(tx)
		},
		Rollback: func(tx *xorm.Engine) error {
			return nil
		},
	})
}

type filterUpdate struct {
	id        int64
	newFilter string
}

func fixProjectViewFilters(tx *xorm.Engine) error {
	// Read all rows first, then apply updates — SQLite doesn't support
	// concurrent reads and writes on the same connection.
	rows, err := tx.DB().Query("SELECT id, filter FROM project_views WHERE filter IS NOT NULL AND filter != ''")
	if err != nil {
		return err
	}

	var updates []filterUpdate
	for rows.Next() {
		var id int64
		var filter string
		if err := rows.Scan(&id, &filter); err != nil {
			rows.Close()
			return err
		}

		if isValidFilterJSON(filter) {
			continue
		}

		// The value is a plain string or malformed JSON — wrap it in the expected object format
		newFilter, err := json.Marshal(map[string]string{"filter": filter})
		if err != nil {
			rows.Close()
			return err
		}

		updates = append(updates, filterUpdate{id: id, newFilter: string(newFilter)})
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, u := range updates {
		_, err = tx.DB().Exec("UPDATE project_views SET filter = ? WHERE id = ?", u.newFilter, u.id)
		if err != nil {
			return err
		}
	}

	return nil
}

type bucketConfigUpdate struct {
	id      int64
	newJSON string
}

func fixProjectViewBucketConfigurations(tx *xorm.Engine) error {
	// Read all rows first, then apply updates — SQLite doesn't support
	// concurrent reads and writes on the same connection.
	rows, err := tx.DB().Query("SELECT id, bucket_configuration FROM project_views WHERE bucket_configuration IS NOT NULL AND bucket_configuration != '' AND bucket_configuration != 'null'")
	if err != nil {
		return err
	}

	var updates []bucketConfigUpdate
	for rows.Next() {
		var id int64
		var bucketConfigRaw string
		if err := rows.Scan(&id, &bucketConfigRaw); err != nil {
			rows.Close()
			return err
		}

		var configs []rawBucketConfig20260216
		if err := json.Unmarshal([]byte(bucketConfigRaw), &configs); err != nil {
			// If we can't even parse the array, skip this row
			continue
		}

		needsUpdate := false
		var newConfigs []newBucketConfig20260216

		for _, config := range configs {
			newConfig := newBucketConfig20260216{
				Title: config.Title,
			}

			if len(config.Filter) == 0 || string(config.Filter) == "null" {
				newConfig.Filter = nil
				newConfigs = append(newConfigs, newConfig)
				continue
			}

			switch config.Filter[0] {
			case '"':
				// It's a JSON string — extract and wrap in object
				var filterString string
				if err := json.Unmarshal(config.Filter, &filterString); err != nil {
					// Can't parse the string, wrap the raw content
					filterString = string(config.Filter)
				}
				newConfig.Filter = &newBucketFilter20260216{
					Filter: filterString,
				}
				needsUpdate = true
			case '{':
				// Already an object — preserve all fields
				var existingFilter newBucketFilter20260216
				if err := json.Unmarshal(config.Filter, &existingFilter); err != nil {
					// Malformed object, try to salvage as plain string
					newConfig.Filter = &newBucketFilter20260216{
						Filter: string(config.Filter),
					}
					needsUpdate = true
				} else {
					newConfig.Filter = &existingFilter
				}
			default:
				// Plain unquoted string (not valid JSON) — wrap it
				newConfig.Filter = &newBucketFilter20260216{
					Filter: string(config.Filter),
				}
				needsUpdate = true
			}

			newConfigs = append(newConfigs, newConfig)
		}

		if !needsUpdate {
			continue
		}

		newJSON, err := json.Marshal(newConfigs)
		if err != nil {
			rows.Close()
			return err
		}

		updates = append(updates, bucketConfigUpdate{id: id, newJSON: string(newJSON)})
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, u := range updates {
		_, err = tx.DB().Exec("UPDATE project_views SET bucket_configuration = ? WHERE id = ?", u.newJSON, u.id)
		if err != nil {
			return err
		}
	}

	return nil
}
