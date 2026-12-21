package main

import (
	"math/rand"
	"strings"
	"testing"
)

// the admins' reserved_names setting keeps names out of the code: a generated name never holds one, and a bad list is refused whole
func TestPostgresReservedNamesSettingKeepsNamesOut(t *testing.T) {
	testPostgres(t)
	key := "test-admin-key-for-reserved-names"
	t.Setenv("ADMIN_KEY", key)
	pgExec(t, `DELETE FROM admin_options WHERE key = 'reserved_names'`)
	defer pgExec(t, `DELETE FROM admin_options WHERE key = 'reserved_names'`)

	seeded := func() []string {
		rng := rand.New(rand.NewSource(20261221))
		return generateNames("dwarf", maxNames, func(k int) int { return rng.Intn(k) })
	}
	before := seeded()
	if len(before) == 0 {
		t.Fatal("no names generated")
	}
	reserved := strings.ToLower(strings.Fields(before[0])[0]) // a given name the generator really serves with this seed

	for _, bad := range []string{"ab", "Tor1n", strings.Repeat("Name, ", reservedNamesMax+1)} {
		if c, j := adminKeyCall(t, "POST", "/api/admin/options", key, map[string]interface{}{"reserved_names": bad}); c != 400 {
			t.Errorf("reserved_names %.30q: %d %v, want 400", bad, c, j)
		}
	}
	if got := reservedNames(); len(got) != 0 {
		t.Fatalf("a refused list was stored: %v", got)
	}
	if c, j := adminKeyCall(t, "POST", "/api/admin/options", key, map[string]interface{}{"reserved_names": "  " + strings.ToUpper(reserved) + " , Saltwhistle Vane "}); c != 200 {
		t.Fatalf("set reserved_names: %d %v", c, j)
	}
	if got := reservedNames(); len(got) != 2 || got[0] != reserved || got[1] != "saltwhistle vane" {
		t.Fatalf("reservedNames() = %v", got)
	}
	for _, n := range seeded() {
		if hit := nameInList(n, []string{reserved}); hit != "" {
			t.Errorf("%q served, holding the reserved name %q", n, hit)
		}
	}
	if nameInList("Saltwhistlevane Dorn", reservedNames()) == "" {
		t.Error("a long reserved name with its space taken out was not found")
	}
}
