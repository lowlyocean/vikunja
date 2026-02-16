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
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"xorm.io/xorm"

	_ "github.com/mattn/go-sqlite3"
)

func setupTestDB(t *testing.T) *xorm.Engine {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test_migration.db")
	engine, err := xorm.NewEngine("sqlite3", dbPath)
	require.NoError(t, err)

	t.Cleanup(func() {
		engine.Close()
	})

	// Create the project_views table matching the schema at the point of this migration
	_, err = engine.DB().Exec(`
		CREATE TABLE project_views (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			title TEXT NOT NULL,
			project_id INTEGER NOT NULL DEFAULT 0,
			view_kind INTEGER NOT NULL DEFAULT 0,
			filter TEXT NULL DEFAULT NULL,
			position REAL NULL,
			bucket_configuration_mode INTEGER DEFAULT 0,
			bucket_configuration TEXT NULL,
			default_bucket_id INTEGER NULL,
			done_bucket_id INTEGER NULL,
			updated DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			created DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)
	`)
	require.NoError(t, err)

	return engine
}

func TestFixProjectViewFilters(t *testing.T) {
	t.Run("plain string filter", func(t *testing.T) {
		engine := setupTestDB(t)
		_, err := engine.DB().Exec(
			"INSERT INTO project_views (id, title, project_id, view_kind, filter) VALUES (?, ?, ?, ?, ?)",
			1, "List", 1, 0, "done = false",
		)
		require.NoError(t, err)

		err = fixProjectViewFilters(engine)
		require.NoError(t, err)

		var filter string
		err = engine.DB().QueryRow("SELECT filter FROM project_views WHERE id = 1").Scan(&filter)
		require.NoError(t, err)
		assert.True(t, isValidFilterJSON(filter), "filter should be valid JSON object, got: %s", filter)

		var obj struct {
			Filter string `json:"filter"`
		}
		require.NoError(t, json.Unmarshal([]byte(filter), &obj))
		assert.Equal(t, "done = false", obj.Filter)
	})

	t.Run("already converted filter object", func(t *testing.T) {
		engine := setupTestDB(t)
		validJSON := `{"filter":"done = false"}`
		_, err := engine.DB().Exec(
			"INSERT INTO project_views (id, title, project_id, view_kind, filter) VALUES (?, ?, ?, ?, ?)",
			1, "List", 1, 0, validJSON,
		)
		require.NoError(t, err)

		err = fixProjectViewFilters(engine)
		require.NoError(t, err)

		var filter string
		err = engine.DB().QueryRow("SELECT filter FROM project_views WHERE id = 1").Scan(&filter)
		require.NoError(t, err)
		assert.Equal(t, validJSON, filter, "already valid filter should not be modified")
	})

	t.Run("NULL filter", func(t *testing.T) {
		engine := setupTestDB(t)
		_, err := engine.DB().Exec(
			"INSERT INTO project_views (id, title, project_id, view_kind, filter) VALUES (?, ?, ?, ?, ?)",
			1, "List", 1, 0, nil,
		)
		require.NoError(t, err)

		err = fixProjectViewFilters(engine)
		require.NoError(t, err)

		var filter *string
		err = engine.DB().QueryRow("SELECT filter FROM project_views WHERE id = 1").Scan(&filter)
		require.NoError(t, err)
		assert.Nil(t, filter, "NULL filter should remain NULL")
	})

	t.Run("empty string filter", func(t *testing.T) {
		engine := setupTestDB(t)
		_, err := engine.DB().Exec(
			"INSERT INTO project_views (id, title, project_id, view_kind, filter) VALUES (?, ?, ?, ?, ?)",
			1, "List", 1, 0, "",
		)
		require.NoError(t, err)

		err = fixProjectViewFilters(engine)
		require.NoError(t, err)

		var filter string
		err = engine.DB().QueryRow("SELECT filter FROM project_views WHERE id = 1").Scan(&filter)
		require.NoError(t, err)
		assert.Equal(t, "", filter, "empty filter should remain empty")
	})

	t.Run("malformed JSON filter starting with brace", func(t *testing.T) {
		engine := setupTestDB(t)
		_, err := engine.DB().Exec(
			"INSERT INTO project_views (id, title, project_id, view_kind, filter) VALUES (?, ?, ?, ?, ?)",
			1, "List", 1, 0, "{broken",
		)
		require.NoError(t, err)

		err = fixProjectViewFilters(engine)
		require.NoError(t, err)

		var filter string
		err = engine.DB().QueryRow("SELECT filter FROM project_views WHERE id = 1").Scan(&filter)
		require.NoError(t, err)
		assert.True(t, isValidFilterJSON(filter), "malformed JSON should be wrapped, got: %s", filter)

		var obj struct {
			Filter string `json:"filter"`
		}
		require.NoError(t, json.Unmarshal([]byte(filter), &obj))
		assert.Equal(t, "{broken", obj.Filter)
	})

	t.Run("filter with special characters", func(t *testing.T) {
		engine := setupTestDB(t)
		_, err := engine.DB().Exec(
			"INSERT INTO project_views (id, title, project_id, view_kind, filter) VALUES (?, ?, ?, ?, ?)",
			1, "List", 1, 0, `priority >= 3 && labels in ("urgent", "important")`,
		)
		require.NoError(t, err)

		err = fixProjectViewFilters(engine)
		require.NoError(t, err)

		var filter string
		err = engine.DB().QueryRow("SELECT filter FROM project_views WHERE id = 1").Scan(&filter)
		require.NoError(t, err)
		assert.True(t, isValidFilterJSON(filter), "filter should be valid JSON object, got: %s", filter)

		var obj struct {
			Filter string `json:"filter"`
		}
		require.NoError(t, json.Unmarshal([]byte(filter), &obj))
		assert.Equal(t, `priority >= 3 && labels in ("urgent", "important")`, obj.Filter)
	})

	t.Run("multiple rows mixed formats", func(t *testing.T) {
		engine := setupTestDB(t)
		_, err := engine.DB().Exec(
			"INSERT INTO project_views (id, title, project_id, view_kind, filter) VALUES (?, ?, ?, ?, ?)",
			1, "List", 1, 0, "done = false",
		)
		require.NoError(t, err)
		_, err = engine.DB().Exec(
			"INSERT INTO project_views (id, title, project_id, view_kind, filter) VALUES (?, ?, ?, ?, ?)",
			2, "List", 2, 0, `{"filter":"done = true"}`,
		)
		require.NoError(t, err)
		_, err = engine.DB().Exec(
			"INSERT INTO project_views (id, title, project_id, view_kind, filter) VALUES (?, ?, ?, ?, ?)",
			3, "List", 3, 0, nil,
		)
		require.NoError(t, err)
		_, err = engine.DB().Exec(
			"INSERT INTO project_views (id, title, project_id, view_kind, filter) VALUES (?, ?, ?, ?, ?)",
			4, "List", 4, 0, "priority > 1",
		)
		require.NoError(t, err)

		err = fixProjectViewFilters(engine)
		require.NoError(t, err)

		// All non-null, non-empty filters should now be valid JSON objects
		rows, err := engine.DB().Query("SELECT id, filter FROM project_views WHERE filter IS NOT NULL AND filter != ''")
		require.NoError(t, err)
		defer rows.Close()

		for rows.Next() {
			var id int64
			var filter string
			require.NoError(t, rows.Scan(&id, &filter))
			assert.True(t, isValidFilterJSON(filter), "row %d: filter should be valid JSON object, got: %s", id, filter)
		}
		require.NoError(t, rows.Err())
	})
}

func TestFixProjectViewBucketConfigurations(t *testing.T) {
	t.Run("string filter in bucket configuration", func(t *testing.T) {
		engine := setupTestDB(t)
		oldConfig := `[{"title":"Todo","filter":"done = false"},{"title":"Done","filter":"done = true"}]`
		_, err := engine.DB().Exec(
			"INSERT INTO project_views (id, title, project_id, view_kind, bucket_configuration_mode, bucket_configuration) VALUES (?, ?, ?, ?, ?, ?)",
			1, "Kanban", 1, 3, 2, oldConfig,
		)
		require.NoError(t, err)

		err = fixProjectViewBucketConfigurations(engine)
		require.NoError(t, err)

		var bucketConfig string
		err = engine.DB().QueryRow("SELECT bucket_configuration FROM project_views WHERE id = 1").Scan(&bucketConfig)
		require.NoError(t, err)

		var configs []newBucketConfig20260216
		require.NoError(t, json.Unmarshal([]byte(bucketConfig), &configs))
		require.Len(t, configs, 2)
		assert.Equal(t, "Todo", configs[0].Title)
		require.NotNil(t, configs[0].Filter)
		assert.Equal(t, "done = false", configs[0].Filter.Filter)
		assert.Equal(t, "Done", configs[1].Title)
		require.NotNil(t, configs[1].Filter)
		assert.Equal(t, "done = true", configs[1].Filter.Filter)
	})

	t.Run("already converted bucket configuration", func(t *testing.T) {
		engine := setupTestDB(t)
		goodConfig := `[{"title":"Todo","filter":{"filter":"done = false"}}]`
		_, err := engine.DB().Exec(
			"INSERT INTO project_views (id, title, project_id, view_kind, bucket_configuration_mode, bucket_configuration) VALUES (?, ?, ?, ?, ?, ?)",
			1, "Kanban", 1, 3, 2, goodConfig,
		)
		require.NoError(t, err)

		err = fixProjectViewBucketConfigurations(engine)
		require.NoError(t, err)

		var bucketConfig string
		err = engine.DB().QueryRow("SELECT bucket_configuration FROM project_views WHERE id = 1").Scan(&bucketConfig)
		require.NoError(t, err)
		assert.Equal(t, goodConfig, bucketConfig, "already valid bucket config should not be modified")
	})

	t.Run("mixed format bucket configuration", func(t *testing.T) {
		engine := setupTestDB(t)
		mixedConfig := `[{"title":"Todo","filter":"done = false"},{"title":"In Progress","filter":{"filter":"done = false && priority > 1"}}]`
		_, err := engine.DB().Exec(
			"INSERT INTO project_views (id, title, project_id, view_kind, bucket_configuration_mode, bucket_configuration) VALUES (?, ?, ?, ?, ?, ?)",
			1, "Kanban", 1, 3, 2, mixedConfig,
		)
		require.NoError(t, err)

		err = fixProjectViewBucketConfigurations(engine)
		require.NoError(t, err)

		var bucketConfig string
		err = engine.DB().QueryRow("SELECT bucket_configuration FROM project_views WHERE id = 1").Scan(&bucketConfig)
		require.NoError(t, err)

		var configs []newBucketConfig20260216
		require.NoError(t, json.Unmarshal([]byte(bucketConfig), &configs))
		require.Len(t, configs, 2)
		require.NotNil(t, configs[0].Filter)
		assert.Equal(t, "done = false", configs[0].Filter.Filter)
		require.NotNil(t, configs[1].Filter)
		assert.Equal(t, "done = false && priority > 1", configs[1].Filter.Filter)
	})

	t.Run("null bucket configuration", func(t *testing.T) {
		engine := setupTestDB(t)
		_, err := engine.DB().Exec(
			"INSERT INTO project_views (id, title, project_id, view_kind, bucket_configuration_mode, bucket_configuration) VALUES (?, ?, ?, ?, ?, ?)",
			1, "Kanban", 1, 3, 2, nil,
		)
		require.NoError(t, err)

		err = fixProjectViewBucketConfigurations(engine)
		require.NoError(t, err)

		var bucketConfig *string
		err = engine.DB().QueryRow("SELECT bucket_configuration FROM project_views WHERE id = 1").Scan(&bucketConfig)
		require.NoError(t, err)
		assert.Nil(t, bucketConfig, "NULL bucket config should remain NULL")
	})

	t.Run("bucket configuration with null filter", func(t *testing.T) {
		engine := setupTestDB(t)
		configWithNull := `[{"title":"Todo","filter":null}]`
		_, err := engine.DB().Exec(
			"INSERT INTO project_views (id, title, project_id, view_kind, bucket_configuration_mode, bucket_configuration) VALUES (?, ?, ?, ?, ?, ?)",
			1, "Kanban", 1, 3, 2, configWithNull,
		)
		require.NoError(t, err)

		err = fixProjectViewBucketConfigurations(engine)
		require.NoError(t, err)

		var bucketConfig string
		err = engine.DB().QueryRow("SELECT bucket_configuration FROM project_views WHERE id = 1").Scan(&bucketConfig)
		require.NoError(t, err)
		assert.Equal(t, configWithNull, bucketConfig, "bucket config with null filter should not be modified")
	})

	t.Run("JSON quoted string filter in bucket configuration", func(t *testing.T) {
		engine := setupTestDB(t)
		quotedConfig := `[{"title":"Todo","filter":"\"done = false\""}]`
		_, err := engine.DB().Exec(
			"INSERT INTO project_views (id, title, project_id, view_kind, bucket_configuration_mode, bucket_configuration) VALUES (?, ?, ?, ?, ?, ?)",
			1, "Kanban", 1, 3, 2, quotedConfig,
		)
		require.NoError(t, err)

		err = fixProjectViewBucketConfigurations(engine)
		require.NoError(t, err)

		var bucketConfig string
		err = engine.DB().QueryRow("SELECT bucket_configuration FROM project_views WHERE id = 1").Scan(&bucketConfig)
		require.NoError(t, err)

		var configs []newBucketConfig20260216
		require.NoError(t, json.Unmarshal([]byte(bucketConfig), &configs))
		require.Len(t, configs, 1)
		require.NotNil(t, configs[0].Filter)
		// The inner quoted string gets extracted
		assert.Equal(t, `"done = false"`, configs[0].Filter.Filter)
	})
}

func TestIsValidFilterJSON(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected bool
	}{
		{"valid filter object", `{"filter":"done = false"}`, true},
		{"valid filter object with extra fields", `{"filter":"done = false","s":"search"}`, true},
		{"valid empty filter object", `{"filter":""}`, true},
		{"plain string", "done = false", false},
		{"empty string", "", false},
		{"number", "42", false},
		{"malformed JSON", "{broken", false},
		{"JSON array", `["a","b"]`, false},
		{"JSON string", `"done = false"`, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := isValidFilterJSON(tt.input)
			assert.Equal(t, tt.expected, result, "isValidFilterJSON(%q)", tt.input)
		})
	}
}
