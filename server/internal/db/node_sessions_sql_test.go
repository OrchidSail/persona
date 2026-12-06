package db

import (
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func canonicalPGType(typ string) string {
	typ = strings.ToLower(strings.TrimSpace(typ))
	if typ == "bool" {
		return "boolean"
	}
	return typ
}

func extractJSONBBuildObjectArgs(sql string) ([][]string, error) {
	const marker = "jsonb_build_object("
	var calls [][]string
	pos := 0
	for {
		idx := strings.Index(sql[pos:], marker)
		if idx < 0 {
			break
		}
		start := pos + idx + len(marker)
		depth := 1
		inQuote := false
		inLineComment := false
		argStart := start
		var args []string
		i := start
		for i < len(sql) && depth > 0 {
			ch := sql[i]
			if inLineComment {
				if ch == '\n' {
					inLineComment = false
				}
				i++
				continue
			}
			if !inQuote && ch == '-' && i+1 < len(sql) && sql[i+1] == '-' {
				inLineComment = true
				i += 2
				continue
			}
			if ch == '\'' {
				inQuote = !inQuote
				i++
				continue
			}
			if !inQuote {
				switch ch {
				case '(':
					depth++
				case ')':
					depth--
					if depth == 0 {
						args = append(args, strings.TrimSpace(sql[argStart:i]))
					}
				case ',':
					if depth == 1 {
						args = append(args, strings.TrimSpace(sql[argStart:i]))
						argStart = i + 1
					}
				}
			}
			i++
		}
		calls = append(calls, args)
		pos = i
	}
	return calls, nil
}

// TestPutNodeSessionSQLParameterConsistency runs without a Postgres fixture so merge shifts in
// PutNodeSession's placeholder numbering (e.g. $53::boolean vs $53::jsonb) fail immediately in unit tests.
func TestPutNodeSessionSQLParameterConsistency(t *testing.T) {
	type paramRef struct {
		num int
		typ string
	}

	castRe := regexp.MustCompile(`\$(\d+)::([a-zA-Z_]+)`)
	anyParamRe := regexp.MustCompile(`\$(\d+)`)
	optCastRe := regexp.MustCompile(`\$(\d+)(?:::([a-zA-Z_]+))?`)

	// 1. Every $N cast across the full statement must agree on one canonical PostgreSQL type.
	paramTypes := map[int]string{}
	for _, m := range castRe.FindAllStringSubmatch(putNodeSessionSQL, -1) {
		num, err := strconv.Atoi(m[1])
		if err != nil {
			t.Fatalf("bad param number %q: %v", m[1], err)
		}
		typ := canonicalPGType(m[2])
		if prev, ok := paramTypes[num]; ok && prev != typ {
			t.Fatalf("parameter $%d has conflicting SQL casts: %s vs %s", num, prev, typ)
		}
		paramTypes[num] = typ
	}

	// 2. Placeholders must form a contiguous 1..maxParam range with no gaps.
	seen := map[int]bool{}
	maxParam := 0
	for _, m := range anyParamRe.FindAllStringSubmatch(putNodeSessionSQL, -1) {
		num, err := strconv.Atoi(m[1])
		if err != nil {
			t.Fatalf("bad param number %q: %v", m[1], err)
		}
		seen[num] = true
		if num > maxParam {
			maxParam = num
		}
	}
	if maxParam == 0 {
		t.Fatal("putNodeSessionSQL has no SQL parameters")
	}
	for i := 1; i <= maxParam; i++ {
		if !seen[i] {
			t.Fatalf("putNodeSessionSQL skips placeholder $%d (max=$%d)", i, maxParam)
		}
	}

	// 3. The Exec call in PutNodeSession must pass exactly maxParam arguments after (ctx, putNodeSessionSQL).
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "node_sessions.go", nil, 0)
	if err != nil {
		t.Fatalf("parse node_sessions.go: %v", err)
	}
	foundExec := false
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) < 2 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Exec" {
			return true
		}
		ident, ok := call.Args[1].(*ast.Ident)
		if !ok || ident.Name != "putNodeSessionSQL" {
			return true
		}
		foundExec = true
		gotArgs := len(call.Args) - 2
		if gotArgs != maxParam {
			t.Fatalf("PutNodeSession Exec passes %d SQL args, want %d", gotArgs, maxParam)
		}
		return false
	})
	if !foundExec {
		t.Fatal("could not locate d.pool.Exec(ctx, putNodeSessionSQL, ...) in node_sessions.go")
	}

	// 4. Every settings JSON key updated in ON CONFLICT (key) DO UPDATE must reference the exact
	// placeholder and canonical type assigned to that key in the INSERT jsonb_build_object.
	parts := strings.Split(putNodeSessionSQL, "ON CONFLICT (key) DO UPDATE")
	if len(parts) != 2 {
		t.Fatalf("expected one ON CONFLICT (key) DO UPDATE clause, found %d splits", len(parts))
	}
	insertCalls, err := extractJSONBBuildObjectArgs(parts[0])
	if err != nil || len(insertCalls) != 1 {
		t.Fatalf("expected 1 INSERT jsonb_build_object call, got %d (err=%v)", len(insertCalls), err)
	}
	insertArgs := insertCalls[0]
	if len(insertArgs)%2 != 0 {
		t.Fatalf("INSERT jsonb_build_object has odd arg count %d", len(insertArgs))
	}
	insertFields := map[string]paramRef{}
	paramOwners := map[int]string{}
	for i := 0; i < len(insertArgs); i += 2 {
		key := strings.Trim(insertArgs[i], "'")
		m := castRe.FindStringSubmatch(insertArgs[i+1])
		if m == nil {
			t.Fatalf("INSERT key %q value %q does not match $N::type", key, insertArgs[i+1])
		}
		num, _ := strconv.Atoi(m[1])
		typ := canonicalPGType(m[2])
		if prev, dup := insertFields[key]; dup {
			t.Fatalf("duplicate INSERT key %q ($%d::%s and $%d::%s)", key, prev.num, prev.typ, num, typ)
		}
		if prevKey, dup := paramOwners[num]; dup {
			t.Fatalf("INSERT placeholder $%d reused by %q and %q", num, prevKey, key)
		}
		insertFields[key] = paramRef{num: num, typ: typ}
		paramOwners[num] = key
	}

	for _, required := range []string{
		"segment_operation", "segment_retired", "automatic_compacts", "fresh_fork", "inherited_title",
		"segment_inputs", "stop_cause", "stop_cause_at",
	} {
		if _, ok := insertFields[required]; !ok {
			t.Fatalf("INSERT jsonb_build_object missing expected key %q", required)
		}
	}

	updateCalls, err := extractJSONBBuildObjectArgs(parts[1])
	if err != nil || len(updateCalls) == 0 {
		t.Fatalf("expected ON CONFLICT jsonb_build_object calls, got %d (err=%v)", len(updateCalls), err)
	}
	for _, args := range updateCalls {
		if len(args)%2 != 0 {
			t.Fatalf("ON CONFLICT jsonb_build_object has odd arg count %d: %v", len(args), args)
		}
		for i := 0; i < len(args); i += 2 {
			key := strings.Trim(args[i], "'")
			valExpr := args[i+1]
			refs := optCastRe.FindAllStringSubmatch(valExpr, -1)
			if key == "started_at_unknown" {
				// started_at_unknown checks $6::timestamptz (started_at) to preserve legacy unknown starts.
				if len(refs) != 1 || refs[0][1] != "6" || canonicalPGType(refs[0][2]) != "timestamptz" {
					t.Fatalf("ON CONFLICT started_at_unknown expression %q must reference only $6::timestamptz", valExpr)
				}
				continue
			}
			want, ok := insertFields[key]
			if !ok {
				t.Fatalf("ON CONFLICT updates unknown key %q not present in INSERT jsonb_build_object", key)
			}
			for _, ref := range refs {
				num, _ := strconv.Atoi(ref[1])
				if num != want.num {
					t.Fatalf("ON CONFLICT key %q references $%d, want $%d (%s)", key, num, want.num, want.typ)
				}
				if ref[2] != "" && canonicalPGType(ref[2]) != want.typ {
					t.Fatalf("ON CONFLICT key %q casts $%d as %s, want %s", key, num, canonicalPGType(ref[2]), want.typ)
				}
			}
		}
	}

	// Verify stop_cause / stop_cause_at tie-breaker in the CASE header references the right params.
	stopAtRef := "$" + strconv.Itoa(insertFields["stop_cause_at"].num)
	stopCauseRef := "$" + strconv.Itoa(insertFields["stop_cause"].num)
	if !strings.Contains(parts[1], "stop_cause_at')::bigint, 0) > "+stopAtRef) {
		t.Fatalf("ON CONFLICT stop_cause_at comparison does not use %s", stopAtRef)
	}
	if !strings.Contains(parts[1], "AND "+stopCauseRef+" <> 'user'") {
		t.Fatalf("ON CONFLICT stop_cause comparison does not use %s", stopCauseRef)
	}
}
