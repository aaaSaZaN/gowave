package system

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"strings"
	"testing"
	"time"

	"gowave/internal/database"
	"gowave/internal/testdb"
)

func TestRestoreRepairsSequencesWithMixedPrimaryKeys(t *testing.T) {
	db := testdb.Open(t)
	var dump bytes.Buffer
	writer := gzip.NewWriter(&dump)
	// The schema also contains tables without id and tables with a non-serial
	// id, so the restore must skip both when repairing sequences.
	if _, err := writer.Write([]byte("COPY public.users (id, short_uuid, username) FROM stdin;\n42\trestored\trestored\n\\.\n")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := NewBackupRestoreService(db).restoreSqlGz(&dump); err != nil {
		t.Fatal(err)
	}
	var restored database.User
	if err := db.First(&restored, 42).Error; err != nil {
		t.Fatal(err)
	}
	next := database.User{Username: "next", ShortUUID: "next"}
	if err := db.Create(&next).Error; err != nil {
		t.Fatal(err)
	}
	if next.ID != 43 {
		t.Fatalf("next user ID = %d, want 43", next.ID)
	}
}

func TestArchiveRestoreIsAtomic(t *testing.T) {
	db := testdb.Open(t)
	service := NewBackupRestoreService(db)
	restore := func(sql string) error {
		t.Helper()
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		if _, err := gz.Write([]byte(sql)); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		path := writeTarGz(t, []tar.Header{{Name: "metadata"}, {Name: "data/dump.sql.gz"}}, map[string]string{"data/dump.sql.gz": buf.String()})
		return service.RestoreFromTarGz(path)
	}
	const header = "COPY public.users (id, short_uuid, username) FROM stdin;\n"
	if err := restore("COPY public._prisma_migrations (id) FROM stdin;\n1\n\\.\n" + header + "42\tfirst\tsaved\n\\.\n"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"SELECT 1;", header + "1\ta\tb\n", header + "1\ta\n\\.\n", header + header, "COPY public.unknown (id) FROM stdin;\n"} {
		if err := restore(bad); err == nil {
			t.Errorf("accepted malformed dump %q", bad)
		}
	}
	var users []database.User
	if err := db.Find(&users).Error; err != nil || len(users) != 1 || users[0].Username != "saved" {
		t.Fatalf("original data lost after rejected restore: %v, %v", users, err)
	}
}

func TestCopyFieldDecoding(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want any
	}{
		{`\N`, nil}, {`\\N`, `\N`}, {`\b\f\n\r\t\v`, "\b\f\n\r\t\v"},
		{`\101\x42\x4a\x4B`, "ABJK"}, {"", ""},
	} {
		got, err := decodePostgresCopyField(tc.raw)
		if err != nil || got != tc.want {
			t.Errorf("%q decoded to %q, want %q: %v", tc.raw, got, tc.want, err)
		}
	}
	if _, err := decodePostgresCopyField("unfinished\\"); err == nil {
		t.Error("accepted trailing escape")
	}
}

func TestCopyHeadersAndTimes(t *testing.T) {
	table, cols, err := parseCopyHeader(`COPY "public"."users" ("id", username) FROM stdin;`)
	if err != nil || table != "users" || strings.Join(cols, ",") != "id,username" {
		t.Fatalf("header = %q %v: %v", table, cols, err)
	}
	for _, bad := range []string{"COPY users", "COPY other.users (id) FROM stdin;", "COPY public.bad-name (id) FROM stdin;", "COPY public.users (bad-name) FROM stdin;"} {
		if _, _, err := parseCopyHeader(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, raw := range []string{"2026-02-01 03:00:00+03", "2026-02-01T00:00:00Z", "2026-02-01 00:00:00"} {
		if got, err := parseDumpTime(raw); err != nil || got != time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC) {
			t.Errorf("time %q = %v, %v", raw, got, err)
		}
	}
	if _, err := parseDumpTime("tomorrow"); err == nil {
		t.Error("accepted invalid timestamp")
	}
}
