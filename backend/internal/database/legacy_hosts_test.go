package database_test

import (
	"testing"

	"gowave/internal/database"
	"gowave/internal/testdb"
)

func TestLegacyHostLinksAreAtomicAndIdempotent(t *testing.T) {
	db := testdb.Open(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if err := db.Exec(sql, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	exec("ALTER TABLE hosts ADD COLUMN nodes text")
	exec("ALTER TABLE hosts ADD COLUMN internal_squads text")
	exec("INSERT INTO nodes (uuid,name,address) VALUES ('n','test','test.example')")
	exec("INSERT INTO hosts (uuid,remark,nodes,internal_squads) VALUES ('h','test',?,?)", `["n","n"]`, `["s"]`)
	if err := database.MigrateSchema(db); err == nil {
		t.Fatal("missing squad should roll back node links")
	}
	verify := func(want int64) {
		t.Helper()
		for _, model := range []any{&database.HostsToNode{}, &database.InternalSquadHostLink{}} {
			var n int64
			if err := db.Model(model).Where("host_uuid='h'").Count(&n).Error; err != nil || n != want {
				t.Fatalf("%T links = %d, want %d: %v", model, n, want, err)
			}
		}
	}
	verify(0)
	exec("INSERT INTO internal_squads (uuid,name) VALUES ('s','squad')")
	for range 2 {
		if err := database.MigrateSchema(db); err != nil {
			t.Fatal(err)
		}
		verify(1)
	}
	for _, col := range []string{"nodes", "internal_squads"} {
		exec("UPDATE hosts SET " + col + "='invalid' WHERE uuid='h'")
		if err := database.MigrateSchema(db); err == nil {
			t.Fatalf("invalid %s accepted", col)
		}
		exec("UPDATE hosts SET " + col + "=NULL WHERE uuid='h'")
		verify(1)
	}
}
