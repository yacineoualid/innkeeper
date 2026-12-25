// SPDX-License-Identifier: AGPL-3.0-only

package store

import "testing"

func TestForLibpq(t *testing.T) {
	for in, want := range map[string][2]string{
		DefaultURL: {"postgres:///innkeeper?host=%2Frun%2Fpostgresql", ""},
		"postgres://ik:s3cr%40t@db.example.com:5433/innkeeper?sslmode=verify-full&pool_max_conns=9": {"postgres://ik@db.example.com:5433/innkeeper?sslmode=verify-full", "s3cr@t"},
		"postgresql://db/innkeeper?user=ik&password=x&default_query_exec_mode=exec":                 {"postgresql://db/innkeeper?user=ik", "x"},
		"host=/run/postgresql dbname=innkeeper":                                                     {"host=/run/postgresql dbname=innkeeper", ""},
	} {
		target, password, err := forLibpq(in)
		if err != nil || target != want[0] || password != want[1] {
			t.Errorf("%s: %q, %q, %v", in, target, password, err)
		}
	}
	if _, _, err := forLibpq("host=db user=ik password=x"); err == nil {
		t.Error("a password would be among the program's arguments")
	}
}
