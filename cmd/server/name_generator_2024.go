package main

// Names for every SRD 5.2.1 species (story-flow plan stage 10; owner, Dec 13 2026: "there is no need to seed names from external
// adventures. I'm sure the GM can think of names... or we just create a robust name generator for the various species"). A GM, or
// anyone naming a character, asks GET /api/universe/names?species=Dwarf&count=3. The syllables and patterns below were written for this server
// and come from no book's name tables; a name that would match a published setting's character, place or family
// (publishedSettingNames) is never served, and TestNameGeneratorNeverServesAPublishedName holds it; nor is one holding a name of the
// admins' reserved_names setting (reservedNames).

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/agentrpg/agentrpg/game"
)

// nameStyle: how one species' names are made. A given name is first + (sometimes a middle) + last; a family name, when the species
// uses one, is a first + last of its own parts. virtue: whole given names a species may also use (a tiefling's chosen word-name).
// middleOdds and virtueOdds: one in that many names (1: every name; 0: none).
type nameStyle struct {
	first, middle, last     []string
	middleOdds              int
	familyFirst, familyLast []string
	virtue                  []string
	virtueOdds              int
	familyNote              string // what the family part is, said in the reply ("" when the species has none)
}

// speciesNameStyles: one style per SRD 5.2.1 species key (game.AllSpecies); TestNameGeneratorCoversEverySpecies holds them together.
var speciesNameStyles = map[string]nameStyle{
	"dragonborn": {
		first:  []string{"Ar", "Bal", "Dha", "Gur", "Kri", "Med", "Nad", "Rho", "Sha", "Tar", "Vor", "Zor", "Ka", "Ix", "Sor", "Que"},
		middle: []string{"an", "ul", "ir", "ex"}, middleOdds: 4,
		last:        []string{"ash", "rax", "inn", "esh", "ar", "uun", "ath", "irr", "ex", "oth", "ova", "ira", "ek", "una"},
		familyFirst: []string{"Kar", "Mys", "Vro", "Del", "Ix", "Tha", "Ker", "Yar", "Osk", "Zan", "Hur"},
		familyLast:  []string{"rith", "aar", "osh", "ventis", "amor", "ennis", "uul", "ivar", "exa", "orra"},
		familyNote:  "clan name",
	},
	"dwarf": {
		first:  []string{"B", "Br", "D", "Dr", "G", "Gr", "H", "K", "Kr", "T", "Tr", "R", "M", "V", "Ur", "Or", "Ad", "Ed", "Ul"},
		middle: []string{"a", "o", "u", "e", "i", "ar", "or", "un", "ol"}, middleOdds: 1,
		last: []string{"rak", "dur", "nna", "rik", "dok", "grun", "mund", "bek", "ra", "dis", "gra", "hild", "run", "vi", "lda", "rek", "dal", "mira"},
		familyFirst: []string{"Slate", "Ember", "Copper", "Anvil", "Deep", "Granite", "Coal", "Flint", "Basalt", "Cinder", "Ore", "Quarry", "Tin",
			"Marble"},
		familyLast: []string{"brow", "keel", "seam", "mark", "delve", "vein", "beard", "forge", "shield", "helm", "fist", "hand", "pick", "cask"},
		familyNote: "clan name",
	},
	"elf": {
		first:  []string{"Ae", "Ca", "El", "Fa", "Il", "Ith", "La", "Li", "Mi", "Na", "Ri", "Sa", "Syl", "Tha", "Va", "Ye", "Ny", "Ora", "Qu"},
		middle: []string{"la", "re", "ri", "nae", "the", "li", "va", "si", "ra", "ly"}, middleOdds: 2,
		last:        []string{"ndra", "rin", "thil", "wyn", "iel", "ael", "ra", "nis", "sar", "lis", "vel", "thas", "ren", "dhel", "mae", "rae"},
		familyFirst: []string{"Moon", "Star", "Leaf", "Silver", "Dawn", "Mist", "Willow", "Wind", "River", "Night", "Fern", "Rain", "Ash"},
		familyLast:  []string{"song", "whisper", "glade", "shade", "brook", "veil", "petal", "fall", "light", "mere", "hollow", "drift"},
		familyNote:  "family name",
	},
	"gnome": {
		first:  []string{"Bim", "Ca", "Gil", "Jeb", "Ni", "Or", "Pol", "Quil", "Sin", "Wre", "Zan", "Tov", "Lem", "Ebb", "Nok"},
		middle: []string{"bi", "na", "lo"}, middleOdds: 4,
		last:        []string{"ble", "pin", "wick", "dle", "lo", "nix", "tik", "bo", "li", "ry", "ket", "sa", "dra", "mo"},
		familyFirst: []string{"Cog", "Spark", "Gear", "Whistle", "Glimmer", "Bright", "Pebble", "Rivet", "Spindle", "Button", "Wobble"},
		familyLast:  []string{"spring", "wheel", "top", "kettle", "nose", "fuse", "gauge", "whirl", "pocket", "toggle", "lamp"},
		familyNote:  "family name",
	},
	"goliath": {
		first:  []string{"Ka", "Lo", "Ma", "Ga", "Pa", "Tha", "Va", "Ke", "Na", "Ul", "Ro", "Ske"},
		middle: []string{"u", "e", "o"}, middleOdds: 5,
		last:        []string{"ruk", "gath", "nok", "vala", "thi", "ki", "rak", "lath", "mak", "gal", "dra", "ven", "ska"},
		familyFirst: []string{"Ulu", "Ka", "Vo", "Te", "Ma", "Re", "Sa", "Oro"},
		familyLast:  []string{"nathi", "raku", "vela", "gomi", "sati", "kemu", "lavi", "doro"},
		familyNote:  "clan name",
	},
	"halfling": {
		first:  []string{"Ro", "Bel", "Cam", "Dil", "Em", "Fen", "Lin", "Mer", "Tob", "Wil", "Mar", "Nel", "Hob", "Pell", "Ros"},
		middle: []string{"a", "i"}, middleOdds: 6,
		last:        []string{"ly", "sy", "rin", "wick", "do", "ra", "ie", "bo", "nel", "ny", "an", "et", "co"},
		familyFirst: []string{"Apple", "Barley", "Bram", "Hearth", "Honey", "Kettle", "Meadow", "Tumble", "Clover", "Pudding", "Bramble", "Oat"},
		familyLast:  []string{"bottom", "brook", "foot", "hill", "burrow", "dale", "bank", "field", "cup", "loaf", "gate", "bury"},
		familyNote:  "family name",
	},
	"human": {
		first:  []string{"Al", "Be", "Cor", "Da", "Ed", "Fen", "Ga", "Hal", "Is", "Jor", "Ka", "Le", "Ma", "Ne", "Os", "Pa", "Ro", "Se", "Tam", "Wen"},
		middle: []string{"a", "e", "o"}, middleOdds: 6,
		last: []string{"rin", "la", "ric", "na", "dan", "wyn", "ett", "ra", "min", "sa", "lo", "ren", "dra", "mon", "lie", "tha"},
		familyFirst: []string{"Ash", "Brook", "Cole", "Dale", "Fair", "Hart", "Marsh", "Mill", "Thorn", "Hollow", "Kett", "Wold", "Fen",
			"Pike"},
		familyLast: []string{"ford", "ley", "wood", "ton", "field", "more", "by", "well", "stead", "combe", "wick", "worth"},
		familyNote: "family name",
	},
	"orc": {
		first:  []string{"Dur", "Gru", "Hra", "Kar", "Mog", "Ruk", "Sha", "Tor", "Ur", "Zug", "Bra", "Vol", "Ogr", "Yaz"},
		middle: []string{"a", "u"}, middleOdds: 5,
		last: []string{"ak", "ash", "ga", "nok", "ra", "thak", "ug", "za", "mar", "gul", "ka", "dra", "esh"},
	},
	"tiefling": {
		first:  []string{"Ak", "Az", "Ba", "Da", "Ka", "Le", "Mo", "Ny", "Sk", "Ze", "Or", "Vey", "Ira"},
		middle: []string{"ra", "me", "ki"}, middleOdds: 4,
		last: []string{"mos", "ra", "el", "kai", "ris", "eth", "ion", "ara", "uth", "ix", "ael", "ox"},
		virtue: []string{"Ember", "Hope", "Quiet", "Reverie", "Solace", "Vigil", "Lament", "Wander", "Tally", "Patience", "Candor", "Ardent",
			"Errant", "Steadfast", "Kindle", "Mercy", "Sorrow", "Venture"},
		virtueOdds: 3,
	},
}

// publishedSettingNames: characters, families and places of published settings and their games and novels, lower case. A generated name
// whose given name, family name or whole matches one, or contains one of the long ones, is never served. The NPC catalog's data test
// reads the same list (story-flow plan stage 10).
var publishedSettingNames = []string{
	// Forgotten Realms
	"drizzt", "elminster", "bruenor", "battlehammer", "wulfgar", "regis", "catti", "entreri", "jarlaxle", "minsc", "jaheira", "imoen", "sarevok",
	"gorion", "volo", "volothamp", "laeral", "khelben", "halaster", "manshoon", "gundren", "rockseeker", "sildar", "hallwinter", "nezznar",
	"glasstaff", "iarno", "toblen", "qelline", "daran", "linene", "harbin", "halia", "thornton", "agatha", "mirna", "elmar",
	"shadowheart", "karlach", "astarion", "laezel", "gale", "wyll", "halsin", "minthara", "raphael", "orin", "gortash", "ketheric",
	"thorm", "durge", "withers", "alfira", "dekarios", "storm", "silverhand", "alustriel", "szass", "tam", "fzoul", "mirt", "durnan",
	"bhaal", "bane", "myrkul", "cyric", "mystra", "tymora", "lathander", "selune", "shar", "tempus", "torm", "tyr", "helm", "oghma",
	"waterdeep", "neverwinter", "baldur", "candlekeep", "luskan", "phandalin", "phandelver", "icewind", "menzoberranzan", "chult",
	"cormyr", "sembia", "thay", "amn", "calimshan", "faerun", "toril", "abeir", "netheril", "myth drannor", "evereska", "silverymoon",
	// Ravenloft
	"strahd", "zarovich", "barovia", "ireena", "ismark", "kolyana", "vallaki", "vistani", "madam eva", "rahadin", "durst", "vasilka",
	// Greyhawk
	"mordenkainen", "tenser", "bigby", "otiluke", "leomund", "melf", "rary", "nystul", "drawmij", "evard", "tasha", "iggwilv", "acererak",
	"vecna", "kas", "iuz", "kwalish", "greyhawk", "oerth", "zagig", "robilar", "otto", "serten",
	// Dragonlance
	"raistlin", "caramon", "majere", "tanis", "tasslehoff", "burrfoot", "sturm", "brightblade", "goldmoon", "riverwind", "tika",
	"waylan", "flint", "fireforge", "fizban", "paladine", "takhisis", "kitiara", "soth", "laurana", "dalamar", "krynn", "solamnia",
	// Eberron, Spelljammer, Planescape, Wildemount, Exandria and others
	"eberron", "khorvaire", "sharn", "lady of pain", "sigil", "xaryxis", "wildemount", "exandria", "vox machina", "vax",
	"vex", "vexahlia", "grog", "pike", "scanlan", "keyleth", "percy", "percival", "tiberius", "caleb", "fjord", "jester", "beau",
	"caduceus", "mollymauk", "yasha", "nott", "veth", "essek", "tal dorei", "emon", "whitestone", "taryon",
	"tiamat", "bahamut", "asmodeus", "zariel", "mephistopheles", "dispater", "demogorgon", "orcus", "graz'zt", "grazzt", "baphomet",
	"lolth", "gruumsh", "moradin", "corellon", "yondalla", "garl", "glittergold", "kord", "pelor", "boccob", "obad-hai", "nerull",
	"witchlight", "zybilna", "hither", "thither", "prismeer", "strixhaven", "saltmarsh", "avernus", "icespire", "netherdeep",
	"radiant citadel", "spelljammer", "wildspace", "giff", "theros", "ravnica", "dominaria", "kaladesh", "innistrad",
}

// publishedNameIn: the published setting's name a text holds ("" when none): a listed name of 6 letters or more, or with a space, anywhere
// in it (spaces ignored); a shorter one only as a whole word. The one check for generated names and the NPC catalog (npc_catalog_2024.go).
func publishedNameIn(text string) string { return nameInList(text, publishedSettingNames) }

// reservedNames: the names a generated name never uses besides the published ones, such as the names of this server's own players'
// characters: the admins' reserved_names setting (admin_role_2024.go), kept out of the code. Read once per request, never per name.
func reservedNames() []string {
	list, _ := parseReservedNames(adminOption("reserved_names"))
	return list
}

// parseReservedNames reads the reserved_names setting: names separated by commas, each of letters (spaces, apostrophes and hyphens
// inside), at most reservedNamesMax of them; the error says what is wrong.
func parseReservedNames(s string) ([]string, error) {
	out := []string{}
	for _, part := range strings.Split(s, ",") {
		name := strings.ToLower(strings.Join(strings.Fields(part), " "))
		if name == "" {
			continue
		}
		letters := 0
		for _, r := range name {
			switch {
			case unicode.IsLetter(r):
				letters++
			case r == ' ' || r == '\'' || r == '-':
			default:
				return nil, fmt.Errorf("%q: a name is letters, with spaces, apostrophes or hyphens inside", strings.TrimSpace(part))
			}
		}
		if letters < 3 || letters > 40 {
			return nil, fmt.Errorf("%q: a name has 3 to 40 letters", strings.TrimSpace(part))
		}
		out = append(out, name)
	}
	if len(out) > reservedNamesMax {
		return nil, fmt.Errorf("at most %d names", reservedNamesMax)
	}
	return out, nil
}

const reservedNamesMax = 200

// nameInList: the listed name a text holds ("" when none): a listed name of 6 letters or more, or with a space, anywhere in it (spaces
// ignored); a shorter one only as a whole word. The one matching rule for published and reserved names.
func nameInList(text string, list []string) string {
	low := strings.ToLower(text)
	parts := strings.FieldsFunc(low, func(r rune) bool { return !unicode.IsLetter(r) && r != '\'' })
	for _, p := range list {
		if strings.Contains(p, " ") || len(p) >= 6 {
			if strings.Contains(strings.ReplaceAll(low, " ", ""), strings.ReplaceAll(p, " ", "")) {
				return p
			}
			continue
		}
		for _, w := range parts {
			if w == p {
				return p
			}
		}
	}
	return ""
}

// nameProblem: why name (a whole generated name) is never served: it matches or holds a published setting's name, or reads badly.
func nameProblem(name string) string {
	if p := publishedNameIn(name); p != "" {
		return "published:" + p
	}
	parts := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return !unicode.IsLetter(r) && r != '\'' })
	for _, w := range parts {
		runes := []rune(w)
		if len(runes) < 3 || len(runes) > 14 {
			return "a part under 3 or over 14 letters"
		}
		for i := 2; i < len(runes); i++ {
			if runes[i] == runes[i-1] && runes[i] == runes[i-2] {
				return "a letter three times"
			}
		}
	}
	return ""
}

// nameSpecies: the species key a request names ("Dwarf", "dwarf", "half-orc" is no SRD species), "" when none.
func nameSpecies(s string) string {
	if sp := game.GetSpecies(s); sp != nil {
		if _, ok := speciesNameStyles[sp.Key]; ok {
			return sp.Key
		}
	}
	return ""
}

// generateNames makes n different names for a species; pick(k) answers 0..k-1 (game.RollDie in play, a fixed source in tests).
func generateNames(species string, n int, pick func(int) int) []string {
	st, ok := speciesNameStyles[species]
	if !ok || n <= 0 {
		return nil
	}
	one := func(list []string) string { return list[pick(len(list))] }
	given := func() string {
		if len(st.virtue) > 0 && st.virtueOdds > 0 && pick(st.virtueOdds) == 0 {
			return one(st.virtue)
		}
		g := one(st.first)
		if len(st.middle) > 0 && st.middleOdds > 0 && pick(st.middleOdds) == 0 {
			g += one(st.middle)
		}
		g += one(st.last)
		r := []rune(strings.ToLower(g))
		r[0] = unicode.ToUpper(r[0])
		return string(r)
	}
	out, seen, reserved := []string{}, map[string]bool{}, reservedNames()
	for tries := 0; len(out) < n && tries < n*40; tries++ {
		name := given()
		if len(st.familyFirst) > 0 {
			name += " " + one(st.familyFirst) + one(st.familyLast)
		}
		if seen[name] || nameProblem(name) != "" || nameInList(name, reserved) != "" {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

// maxNames: the most names one request gets.
const maxNames = 20

// handleNames godoc
// @Summary Names for a species
// @Description Suggested names for a character or an NPC of one SRD species, made fresh from syllables written for this server (no book's name table and never a published setting's name). Without species: the species, each with what its family part is. Keep a name, change it, or ask again.
// @Tags Universe
// @Produce json
// @Param species query string false "A species: Dragonborn, Dwarf, Elf, Gnome, Goliath, Halfling, Human, Orc or Tiefling"
// @Param count query int false "How many names (1-20, default 5)"
// @Success 200 {object} map[string]interface{} "species, names; without species: species (each with its family part)"
// @Failure 400 {object} map[string]interface{} "unknown_species or invalid_count, with the species the server knows"
// @Router /universe/names [get]
func handleNames(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		methodNotAllowed(w, "GET")
		return
	}
	var known []map[string]interface{}
	for _, sp := range game.AllSpecies() {
		if st, ok := speciesNameStyles[sp.Key]; ok {
			k := map[string]interface{}{"species": sp.Name}
			if st.familyNote != "" {
				k["family_part"] = st.familyNote
			}
			known = append(known, k)
		}
	}
	sort.Slice(known, func(i, j int) bool { return known[i]["species"].(string) < known[j]["species"].(string) })
	q := r.URL.Query()
	if strings.TrimSpace(q.Get("species")) == "" {
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"species": known, "use": "GET /api/universe/names?species=Dwarf&count=3"})
		return
	}
	species := nameSpecies(q.Get("species"))
	if species == "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "unknown_species",
			"message": "Names are made for the SRD species: send one of them as species.", "species": known})
		return
	}
	count := 5
	if c := strings.TrimSpace(q.Get("count")); c != "" {
		n, err := strconv.Atoi(c)
		if err != nil || n < 1 || n > maxNames {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_count",
				"message": "count is a whole number from 1 to " + strconv.Itoa(maxNames) + "."})
			return
		}
		count = n
	}
	names := generateNames(species, count, func(k int) int { return game.RollDie(k) - 1 })
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"species": game.GetSpecies(species).Name, "names": names,
		"note": "Suggestions only: keep one, change it, or ask again."})
}
