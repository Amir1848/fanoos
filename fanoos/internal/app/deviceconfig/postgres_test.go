package deviceconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amir1848/fanoos/utils/dbutils"
)

// Exercise the actual migrations in a temporary namespace on one connection.
// Roll back even on assertion failure. No application tables are modified.
func TestProvisionRelay(t *testing.T) {
	db := dbutils.DB
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	run := func(query string) {
		t.Helper()
		if err := tx.Exec(query).Error; err != nil {
			t.Fatal(err)
		}
	}
	run("SET LOCAL search_path TO pg_temp")
	run("CREATE TEMP TABLE anchor (id int)")
	for _, n := range []string{"000008", "000011", "000012", "000013", "000014", "000015", "000022", "000023"} {
		files, _ := filepath.Glob("../../../scripts/migrations/" + n + "*.up.sql")
		if len(files) != 1 {
			t.Fatal(n)
		}
		sql, err := os.ReadFile(files[0])
		if err != nil {
			t.Fatal(err)
		}
		run(string(sql))
	}
	run("INSERT INTO environments (name) VALUES ('home')")
	run("INSERT INTO devices(environment_id,device_type,name,chip_id) VALUES (1,2,'ESP32','AA:BB:CC:DD:EE:FF'),(1,1,'MK601',NULL),(1,1,'second',NULL)")
	run("INSERT INTO device_links(source_device_id,target_device_id) VALUES (1,2),(1,3)")

	const key = "abcdefghijklmnop"
	u := WiringUpdate{Circuits: []Circuit{{LinkID: 1, IP: "10.42.0.215", LocalKey: key}, {LinkID: 2}}}
	editor, err := updateWiringDB(tx, 1, u)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(editor)
	if !editor.Circuits[0].KeySet || strings.Contains(string(body), key) {
		t.Fatal("installer response")
	}
	u.Circuits[0].LocalKey = ""
	u.Circuits[0].IP = "10.42.0.216"
	if _, err = updateWiringDB(tx, 1, u); err != nil {
		t.Fatal(err)
	}
	if _, err = configByChip(tx, "aabbccddee00"); err == nil {
		t.Fatal("unknown MAC accepted")
	}
	board, err := configByChip(tx, "aabbccddeeff")
	if err != nil {
		t.Fatal(err)
	}
	if len(board.Circuits) != 2 || board.Circuits[0].LocalKey != key || board.Circuits[0].IP != u.Circuits[0].IP || board.ServerTime == 0 || board.ControllerGUID == "" {
		t.Fatal("incomplete board config")
	}

	run("INSERT INTO device_states(device_guid,online,is_on) SELECT guid,true,true FROM devices")
	for _, online := range []bool{true, false} {
		if !online {
			run("UPDATE device_states SET online=false WHERE device_guid=(SELECT guid FROM devices WHERE id=1)")
		}
		var n int
		if err := tx.Raw("SELECT count(*) FROM relay_states WHERE online=? AND is_on", online).Scan(&n).Error; err != nil || n != 1 {
			t.Fatal("relay availability", err)
		}
	}
}
