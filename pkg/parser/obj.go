// Package parser handles loading Dark Pawns world files.
package parser

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/zax0rz/darkpawns/pkg/errlog"
)

const (
	// Max object affects, matching C's MAX_OBJ_AFFECT (structs.h line 656)
	MAX_OBJ_AFFECT = 6

	// Item type constants matching structs.h (used for container weight validation)
	ITEM_DRINKCON = 17
	ITEM_FOUNTAIN = 23
)

// Obj represents a parsed object from a .obj file.
type Obj struct {
	VNum         int
	Keywords     string
	ShortDesc    string
	LongDesc     string
	ActionDesc   string
	TypeFlag     int
	ExtraFlags   [4]int
	WearFlags    [4]int
	Values       [4]int
	Weight       int
	Cost         int
	LoadPercent  float64
	Affects      []ObjAffect
	ExtraDescs   []ExtraDesc
	ScriptName   string
	LuaFunctions int

	// Timer mirrors C's obj_flags.timer (db.c:1431's "%d %d %f" reader
	// never loads one and oedit's writer never emits one, so it is always 0
	// for file-loaded prototypes — in-memory only, like C). oedit's
	// OEDIT_TIMER sets it on the live prototype and read_object's shallow
	// copy carries it into instances (oedit.c:1260-1263, db.c:1951).
	Timer int
}

// ObjAffect represents an object affect (stat modifier).
type ObjAffect struct {
	Location int
	Modifier int
}

// ExtraDesc represents an extra description on an object.
//
// C's struct extra_descr_data holds two pointers, keyword and description, and
// NULL differs from an allocated empty string: fread_string returns NULL for an
// empty tilde field at load (src/db.c:2736-2740), while the OLC string editor
// can leave an allocated empty description (src/improved-edit.c:193-211) and
// str_udup never yields a NULL keyword (src/olc.c:520-523). The two flags below
// carry that distinction. Both are false for C's common allocated case, so the
// zero value means "present" and every existing producer is unchanged; they are
// never serialised (json:"-"), because C's object save stores no extra
// descriptions (src/objsave.c has no ex_description), so presence never has to
// survive a player save.
type ExtraDesc struct {
	Keywords    string
	Description string

	// NullKeyword and NullDescription mirror C's two NULL pointers.
	NullKeyword     bool `json:"-"`
	NullDescription bool `json:"-"`
}

// NewLoadedExtraDesc builds an ExtraDesc with C's fread_string load rule: an
// empty tilde field loads as a NULL pointer (src/db.c:2736-2740). Callers that
// reconstruct an extra description from stored text must use this rather than
// the zero value.
func NewLoadedExtraDesc(keywords, description string) ExtraDesc {
	return ExtraDesc{
		Keywords:        keywords,
		Description:     description,
		NullKeyword:     keywords == "",
		NullDescription: description == "",
	}
}

// lineBuffer is defined in mob.go (shared between obj and mob parsers).

// ParseObjFile parses a single .obj file and returns all objects.
func ParseObjFile(path string) ([]Obj, error) {
	cleanPath, err := validateWorldPath(path)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(cleanPath) // #nosec G703 — world data, trusted internal path
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer errlog.Close(file, "parse object file", "path", path)

	var objs []Obj
	lb := &lineBuffer{scanner: newWorldScanner(file)}

	for lb.Scan() {
		line := strings.TrimSpace(lb.Text())

		if line == "" || strings.HasPrefix(line, "*") {
			continue
		}

		if strings.HasPrefix(line, "#") {
			vnum, err := strconv.Atoi(line[1:])
			if err != nil {
				// Non-numeric vnum — skip
				continue
			}
			if vnum == 99999 {
				// End-of-file sentinel
				break
			}

			obj, nextLine, err := parseObj(lb, vnum)
			if err != nil {
				return nil, fmt.Errorf("parse obj %d: %w", vnum, err)
			}
			objs = append(objs, obj)

			// parseObj consumed the next #VNUM line — put it back so the
			// outer loop sees it on the next iteration.
			if nextLine != "" {
				lb.Unread(nextLine)
			}
		}
	}

	if err := lb.Err(); err != nil {
		return nil, fmt.Errorf("scan %s: %w", path, err)
	}

	return objs, nil
}

// parseObj parses one object record. Returns the object, the next unconsumed
// line (the #VNUM that terminated the E/A block), and any error.
func parseObj(lb *lineBuffer, vnum int) (Obj, string, error) {
	obj := Obj{VNum: vnum}

	// Keywords (ends with ~)
	if !lb.Scan() {
		return obj, "", fmt.Errorf("expected obj keywords")
	}
	obj.Keywords = strings.TrimSuffix(lb.Text(), "~")

	// Short description (ends with ~)
	if !lb.Scan() {
		return obj, "", fmt.Errorf("expected obj short desc")
	}
	obj.ShortDesc = cFixShortDescArticle(strings.TrimSuffix(lb.Text(), "~"))

	// Long description (ends with ~)
	if !lb.Scan() {
		return obj, "", fmt.Errorf("expected obj long desc")
	}
	obj.LongDesc = strings.TrimSuffix(lb.Text(), "~")

	// Action descriptions can span multiple lines in the production object
	// files. Reading only one line shifts all numeric fields that follow.
	var err error
	obj.ActionDesc, err = readObjTildeString(lb)
	if err != nil {
		return obj, "", fmt.Errorf("expected obj action desc: %w", err)
	}

	// Type flag and flags line
	if !lb.Scan() {
		return obj, "", fmt.Errorf("expected obj type/flags line")
	}
	flags := strings.Fields(lb.Text())
	if len(flags) >= 9 {
		obj.TypeFlag, _ = strconv.Atoi(flags[0])
		for i := range 4 {
			obj.ExtraFlags[i] = parseFlag(flags[1+i])
		}
		for i := range 4 {
			obj.WearFlags[i] = parseFlag(flags[5+i])
		}
	}

	// Values line
	if !lb.Scan() {
		return obj, "", fmt.Errorf("expected obj values line")
	}
	values := strings.Fields(lb.Text())
	for i := 0; i < 4 && i < len(values); i++ {
		obj.Values[i], _ = strconv.Atoi(values[i])
	}

	// Weight, cost, load percent line
	if !lb.Scan() {
		return obj, "", fmt.Errorf("expected obj weight/cost line")
	}
	wcl := strings.Fields(lb.Text())
	if len(wcl) >= 3 {
		obj.Weight, _ = strconv.Atoi(wcl[0])
		obj.Cost, _ = strconv.Atoi(wcl[1])
		obj.LoadPercent, _ = strconv.ParseFloat(wcl[2], 64)
	}

	// Auto-cap the first letter of the long description (matching C behavior in parse_object)
	if len(obj.LongDesc) > 0 {
		runes := []rune(obj.LongDesc)
		runes[0] = toUpper(runes[0])
		obj.LongDesc = string(runes)
	}

	// Container weight validation (matching C behavior in parse_object)
	// For drink containers and fountains, ensure weight >= max fill volume
	if obj.TypeFlag == ITEM_DRINKCON || obj.TypeFlag == ITEM_FOUNTAIN {
		if obj.Weight < obj.Values[1] {
			obj.Weight = obj.Values[1] + 5
		}
	}

	// Parse extra descriptions (E), affects (A), and scripts (S) until "$" or next "#VNUM".
	// When we see a "#" line, return it as nextLine so the caller can unread it.
	var nextLine string
	for lb.Scan() {
		line := strings.TrimSpace(lb.Text())

		if line == "$" {
			break
		}
		if strings.HasPrefix(line, "#") {
			// Next object's vnum — hand back to caller
			nextLine = line
			break
		}

		if line == "E" {
			// Extra description: keywords~ then multi-line desc ending with ~
			var ed ExtraDesc
			if lb.Scan() {
				ed.Keywords = strings.TrimSuffix(lb.Text(), "~")
			}
			// fread_string's rule again (src/db.c:2690-2744), in the LF spelling
			// the room reader uses (readTildeString, wld.go).
			var descText strings.Builder
			for lb.Scan() {
				descLine := lb.Text()
				if before, _, ok := strings.Cut(descLine, "~"); ok {
					descText.WriteString(before)
					break
				}
				descText.WriteString(descLine)
				descText.WriteString(tildeLineBreak(descLine))
			}
			// C's fread_string turns an empty tilde field into a NULL pointer
			// (src/db.c:2736-2740); NewLoadedExtraDesc carries that presence.
			ed = NewLoadedExtraDesc(ed.Keywords, descText.String())
			obj.ExtraDescs = append(obj.ExtraDescs, ed)
		}

		if line == "S" || strings.HasPrefix(line, "S ") {
			// Script line: S <name> <lua_functions>, all on this line.
			// C's parse_object reads it with sscanf(line + 1, " %s %d", ...)
			// from the same get_line (db.c:1464-1468); the object file's S is
			// the script attach, not a terminator (unlike the room file's S).
			scriptLine := strings.TrimSpace(strings.TrimPrefix(line, "S"))
			scriptFields := strings.Fields(scriptLine)
			if len(scriptFields) >= 1 {
				obj.ScriptName = scriptFields[0]
			}
			if len(scriptFields) >= 2 {
				obj.LuaFunctions, _ = strconv.Atoi(scriptFields[1])
			}
		}

		if line == "A" {
			// Affect: location modifier
			// C enforces MAX_OBJ_AFFECT (structs.h:656) — limit in Go too
			if len(obj.Affects) >= MAX_OBJ_AFFECT {
				// Consume the affect line but discard it
				lb.Scan() // consumed and discarded
				continue
			}
			if lb.Scan() {
				affectFields := strings.Fields(lb.Text())
				if len(affectFields) >= 2 {
					var aff ObjAffect
					aff.Location, _ = strconv.Atoi(affectFields[0])
					aff.Modifier, _ = strconv.Atoi(affectFields[1])
					obj.Affects = append(obj.Affects, aff)
				}
			}
		}
	}

	return obj, nextLine, nil
}

// readObjTildeString mirrors C's fread_string (src/db.c:2690-2744): source
// newlines before the terminating line become CRLF, which is C's own storage,
// while text after the first '~' is ignored. A line that is only a carriage
// return is stored as CR CRLF, as fread_string keeps it (src/db.c:2711-2716).
func readObjTildeString(lb *lineBuffer) (string, error) {
	var result strings.Builder
	for lb.Scan() {
		line := lb.Text()
		if before, _, ok := strings.Cut(line, "~"); ok {
			result.WriteString(before)
			return result.String(), nil
		}
		result.WriteString(line)
		result.WriteString("\r\n")
	}
	return "", fmt.Errorf("unexpected EOF while reading ~-terminated string")
}

// parseFlag converts a flag value to an integer.
// Dark Pawns stores flags as plain integers (e.g. "8193"), not CircleMUD's
// letter-encoded bitmasks. We try integer parse first, fall back to letters.
// This matches C's asciiflag_conv() in db.c:751-772 which does the same logic.
func parseFlag(s string) int {
	// Try plain integer first (Dark Pawns format)
	if v, err := strconv.Atoi(s); err == nil {
		return v
	}
	// Fall back to letter-encoded bitmask (original CircleMUD format, asciiflag_conv)
	result := 0
	for _, c := range s {
		if c >= 'a' && c <= 'z' {
			result |= 1 << (c - 'a')
		} else if c >= 'A' && c <= 'Z' {
			result |= 1 << (26 + c - 'A')
		}
	}
	return result
}

// toUpper converts a rune to uppercase, matching C toupper() behavior.
func toUpper(r rune) rune {
	if r >= 'a' && r <= 'z' {
		return r - 32
	}
	return r
}

// ParseAllObjFiles parses all .obj files in a directory.
func ParseAllObjFiles(dir string) ([]Obj, error) {
	if _, err := validateWorldPath(dir); err != nil {
		return nil, err
	}

	fileNames, err := indexedDataFileNames(dir, ".obj")
	if err != nil {
		return nil, err
	}

	var allObjs []Obj
	for _, fileName := range fileNames {
		path := filepath.Join(dir, fileName)
		objs, err := ParseObjFile(path)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", fileName, err)
		}

		allObjs = append(allObjs, objs...)
	}

	return allObjs, nil
}
