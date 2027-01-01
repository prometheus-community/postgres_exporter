// Copyright 2023 The Prometheus Authors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package collector

import (
	"slices"
	"testing"
)

func TestBuildExclusionClause(t *testing.T) {
	tests := []struct {
		description  string
		databases    []string
		users        []string
		expected     string
		expectedArgs []any
	}{
		{
			description: "no exclusions",
		},
		{
			description:  "one database",
			databases:    []string{"rdsadmin"},
			expected:     "AND pg_database.datname NOT IN ($1) ",
			expectedArgs: []any{"rdsadmin"},
		},
		{
			description:  "users only start at $1",
			users:        []string{"monitoring", "readonly"},
			expected:     "AND pg_get_userbyid(userid) NOT IN ($1, $2) ",
			expectedArgs: []any{"monitoring", "readonly"},
		},
		{
			description:  "user placeholders continue after databases",
			databases:    []string{"a", "b"},
			users:        []string{"c"},
			expected:     "AND pg_database.datname NOT IN ($1, $2) AND pg_get_userbyid(userid) NOT IN ($3) ",
			expectedArgs: []any{"a", "b", "c"},
		},
		{
			description:  "special characters stay out of the SQL text",
			databases:    []string{`a'; DROP TABLE x--`, `back\slash`, "$1", ""},
			expected:     "AND pg_database.datname NOT IN ($1, $2, $3, $4) ",
			expectedArgs: []any{`a'; DROP TABLE x--`, `back\slash`, "$1", ""},
		},
	}

	for _, tt := range tests {
		t.Run(tt.description, func(t *testing.T) {
			var c PGStatStatementsCollector
			var args []any
			got := c.buildExclusionClause(tt.databases, pgStatStatementExcludeDatabases, &args)
			got += c.buildExclusionClause(tt.users, pgStatStatementExcludeUsers, &args)
			if got != tt.expected {
				t.Errorf("clause = %q, want %q", got, tt.expected)
			}
			if !slices.Equal(args, tt.expectedArgs) {
				t.Errorf("args = %q, want %q", args, tt.expectedArgs)
			}
		})
	}
}
