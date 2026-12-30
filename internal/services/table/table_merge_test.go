package services

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
)

func mcol(title, uidt, name string) dto.ColumnResponse {
	c := col(title, uidt, nil)
	c.ColumnName = name
	return c
}

func mtable(title string, user ...dto.ColumnResponse) *mergeTable {
	t := &mergeTable{user: user, live: user}
	t.model = tenant.Model{Title: title}
	t.chosen = user
	return t
}

func hasError(p *mergePlan, part string) bool {
	for _, e := range p.errors {
		if strings.Contains(e, part) {
			return true
		}
	}
	return false
}

func TestMergeTypesFit(t *testing.T) {
	if !mergeTypesFit("number", "number") || !mergeTypesFit("text", "longText") || !mergeTypesFit("longText", "text") {
		t.Fatal("same types, and text with long text, must fit")
	}
	if mergeTypesFit("text", "number") || mergeTypesFit("select", "text") {
		t.Fatal("different types must not fit")
	}
}

func TestMergeMapColumnsByName(t *testing.T) {
	name, phone, city := mcol("Name", "text", "name"), mcol("Phone", "text", "phone"), mcol("City", "text", "city")
	base := mtable("A", name, phone, city)
	p := &mergePlan{baseTbl: base, newTable: true}
	p.baseFields()

	fullName, mobile, cityB, notes := mcol("Full name", "text", "fn"), mcol("Mobile", "text", "mo"), mcol("city", "text", "ci"), mcol("Notes", "longText", "no")
	in := mtable("B", fullName, mobile, cityB, notes)
	in.in.ColumnMap = map[string]string{fullName.ID.String(): name.ID.String(), mobile.ID.String(): phone.ID.String(), notes.ID.String(): dto.MergeMapSkip}
	got := p.mapMergeColumns(in, map[string]*mergeField{})
	if len(p.errors) != 0 {
		t.Fatalf("errors: %v", p.errors)
	}
	if got[fullName.ID.String()].title != "Name" || got[mobile.ID.String()].title != "Phone" {
		t.Fatal("chosen targets not used")
	}
	if got[cityB.ID.String()] == nil || got[cityB.ID.String()].title != "City" || got[cityB.ID.String()].isNew {
		t.Fatal("a column with the same name (any case) and type must go to it")
	}
	if _, ok := got[notes.ID.String()]; ok {
		t.Fatal("a skipped column must not be mapped")
	}
}

func TestMergeMapColumnsNewAndErrors(t *testing.T) {
	name, age := mcol("Name", "text", "name"), mcol("Age", "number", "age")
	base := mtable("A", name, age)
	p := &mergePlan{baseTbl: base, newTable: true}
	p.baseFields()
	newFields := map[string]*mergeField{}

	// no match by name: a new column; the same name from another table shares it
	address1, address2 := mcol("Address", "text", "ad"), mcol("Address", "text", "ad")
	p.mapMergeColumns(mtable("B", address1), newFields)
	p.mapMergeColumns(mtable("C", address2), newFields)
	if len(p.fields) != 3 || !p.fields[2].isNew || p.fields[2].title != "Address" {
		t.Fatalf("fields = %d", len(p.fields))
	}
	// a new column whose name is taken by a column of another type gets (2)
	ageText := mcol("Age", "text", "ag")
	p.mapMergeColumns(mtable("D", ageText), newFields)
	if p.fields[3].title != "Age (2)" {
		t.Fatalf("title = %q", p.fields[3].title)
	}

	// a text column cannot go into a number column
	bad := mtable("E", mcol("Years", "text", "y"))
	bad.in.ColumnMap = map[string]string{bad.chosen[0].ID.String(): age.ID.String()}
	p.mapMergeColumns(bad, newFields)
	if !hasError(p, "the column types do not match") {
		t.Fatalf("errors = %v", p.errors)
	}
	// two columns into one
	p.errors = nil
	x, y := mcol("X", "text", "x"), mcol("Y", "text", "y")
	two := mtable("F", x, y)
	two.in.ColumnMap = map[string]string{x.ID.String(): name.ID.String(), y.ID.String(): name.ID.String()}
	p.mapMergeColumns(two, newFields)
	if !hasError(p, "both go to “Name”") {
		t.Fatalf("errors = %v", p.errors)
	}
}

func TestMergeAddMissingOptions(t *testing.T) {
	f := &mergeField{uidt: "select", meta: map[string]interface{}{"options": []interface{}{map[string]interface{}{"option": "Gold"}}}}
	src := dto.ColumnResponse{UIDT: "select", Meta: map[string]interface{}{"options": []interface{}{map[string]interface{}{"option": "Gold"}, map[string]interface{}{"option": "Silver"}}}}
	addMissingOptions(f, src)
	if names := optionNames(f.meta); len(names) != 2 || names[1] != "Silver" || !f.optionsAdded {
		t.Fatalf("options = %v", names)
	}
	text := &mergeField{uidt: "text", meta: map[string]interface{}{}}
	addMissingOptions(text, src)
	if len(text.meta) != 0 {
		t.Fatal("only select fields get options")
	}
}

func TestMergePreviewRows(t *testing.T) {
	name, phone := mcol("Name", "text", "name"), mcol("Phone", "text", "phone")
	a := mtable("A", name, phone)
	a.rows = []map[string]interface{}{{"name": "Ravi", "phone": "111"}}
	a.ids = []string{"1"}
	fn, mob := mcol("Full name", "text", "fn"), mcol("Mobile", "text", "mo")
	b := mtable("B", fn, mob)
	b.rows = []map[string]interface{}{{"fn": "Neha", "mo": "444"}}
	b.ids = []string{"2"}
	b.in.ColumnMap = map[string]string{fn.ID.String(): name.ID.String(), mob.ID.String(): phone.ID.String()}

	p := &mergePlan{req: dto.MergeTablesRequest{Kind: dto.MergeKindRows, NewTableTitle: "All"}, title: "All", baseTbl: a, incoming: []*mergeTable{b}, newTable: true,
		rowsMap: map[*mergeTable]map[string]*mergeField{}}
	p.baseFields()
	p.rowsMap[b] = p.mapMergeColumns(b, map[string]*mergeField{})
	p.addedRows, p.rowCount = 2, 2
	pv := p.preview()
	if pv.Result.Title != "All" || pv.Result.ColumnCount != 2 || pv.Result.RowCount != 2 || len(pv.Result.SampleRows) != 2 {
		t.Fatalf("preview = %+v", pv.Result)
	}
	if pv.Result.SampleRows[1][name.ID.String()] != "Neha" || pv.Result.SampleRowTables[0] != "A" || pv.Result.SampleRowTables[1] != "B" {
		t.Fatalf("sample = %v %v", pv.Result.SampleRows, pv.Result.SampleRowTables)
	}
	if pv.Errors == nil || pv.Warnings == nil {
		t.Fatal("errors and warnings must be empty lists, not null")
	}
}

func TestMergePickColumns(t *testing.T) {
	name, link, formula, price := mcol("Name", "text", "name"), mcol("Orders", "links", "ord"), mcol("Label", "formula", "lbl"), mcol("Price", "number", "pr")
	tb := &mergeTable{user: []dto.ColumnResponse{name, link, formula, price}}
	tb.model = tenant.Model{Title: "A"}
	base := &mergeTable{}
	p := &mergePlan{baseTbl: base, newTable: true}
	tableManagementService{}.pickMergeColumns(p, tb)
	if len(tb.chosen) != 2 || len(p.warnings) != 1 || !strings.Contains(p.warnings[0], "Link, lookup and formula columns (Orders, Label) of “A” are not merged.") {
		t.Fatalf("chosen %d, warnings %v", len(tb.chosen), p.warnings)
	}
	// chosen explicitly: a link column is refused
	tb2 := &mergeTable{user: tb.user, model: tb.model, in: dto.MergeTableInput{ColumnIDs: []string{link.ID.String(), price.ID.String()}}}
	p = &mergePlan{baseTbl: base, newTable: true}
	tableManagementService{}.pickMergeColumns(p, tb2)
	if !hasError(p, "“Orders” is a link field and cannot be merged.") {
		t.Fatalf("errors = %v", p.errors)
	}
	// nothing chosen
	tb3 := &mergeTable{user: tb.user, model: tb.model, in: dto.MergeTableInput{ColumnIDs: []string{}}}
	p = &mergePlan{baseTbl: base, newTable: true}
	tableManagementService{}.pickMergeColumns(p, tb3)
	if !hasError(p, "Choose at least one column of “A”.") {
		t.Fatalf("errors = %v", p.errors)
	}
}

func TestMergeDeletableTables(t *testing.T) {
	base, b := &mergeTable{}, &mergeTable{}
	rows := &mergePlan{req: dto.MergeTablesRequest{Kind: dto.MergeKindRows}, baseTbl: base, incoming: []*mergeTable{b}}
	rows.newTable = true
	if got := rows.deletableTables(); len(got) != 2 {
		t.Fatalf("a rows merge into a new table deletes from every table, got %d", len(got))
	}
	rows.newTable = false
	if got := rows.deletableTables(); len(got) != 1 || got[0] != b {
		t.Fatal("the target is never deleted from")
	}
	cols := &mergePlan{req: dto.MergeTablesRequest{Kind: dto.MergeKindColumns}, baseTbl: base, incoming: []*mergeTable{b}, newTable: true}
	if got := cols.deletableTables(); len(got) != 1 || got[0] != b {
		t.Fatal("a columns merge deletes only the brought columns of the other tables")
	}
}

func TestMergeFairShares(t *testing.T) {
	cases := []struct {
		sizes []int
		total int
		want  []int
	}{
		{[]int{10305, 5}, 100, []int{95, 5}},
		{[]int{10305, 8000}, 100, []int{50, 50}},
		{[]int{3, 0, 200}, 100, []int{3, 0, 97}},
		{[]int{2, 3}, 100, []int{2, 3}},
		{[]int{500, 500, 500}, 100, []int{34, 33, 33}},
	}
	for _, c := range cases {
		got := fairShares(c.sizes, c.total)
		if len(got) != len(c.want) {
			t.Fatalf("%v: got %v", c.sizes, got)
		}
		sum := 0
		for i := range got {
			sum += got[i]
			if got[i] != c.want[i] {
				t.Fatalf("%v of %d: got %v, want %v", c.sizes, c.total, got, c.want)
			}
		}
	}
}

func TestMergeSampleShowsEveryTable(t *testing.T) {
	name := mcol("Name", "text", "name")
	a := mtable("A", name)
	for i := 0; i < 300; i++ {
		a.rows = append(a.rows, map[string]interface{}{"name": "a"})
	}
	fn := mcol("Full name", "text", "fn")
	b := mtable("B", fn)
	b.in.ColumnMap = map[string]string{fn.ID.String(): name.ID.String()}
	for i := 0; i < 5; i++ {
		b.rows = append(b.rows, map[string]interface{}{"fn": "b"})
	}
	p := &mergePlan{req: dto.MergeTablesRequest{Kind: dto.MergeKindRows, NewTableTitle: "C"}, baseTbl: a, incoming: []*mergeTable{b}, newTable: true,
		rowsMap: map[*mergeTable]map[string]*mergeField{}}
	p.baseFields()
	p.rowsMap[b] = p.mapMergeColumns(b, map[string]*mergeField{})
	pv := p.preview()
	if len(pv.Result.SampleRows) != 100 {
		t.Fatalf("sample = %d rows", len(pv.Result.SampleRows))
	}
	fromB := 0
	for _, from := range pv.Result.SampleRowTables {
		if from == "B" {
			fromB++
		}
	}
	if fromB != 5 || pv.Result.SampleRowTables[99] != "B" {
		t.Fatalf("the 5 rows of B must be in the sample, got %d", fromB)
	}
}

func TestMergeSampleIntoExistingTableShowsItsRowsAndTheAddedOnes(t *testing.T) {
	name := mcol("Name", "text", "name")
	a := mtable("A", name)
	for i := 0; i < 12; i++ {
		a.rows = append(a.rows, map[string]interface{}{"name": "old"})
	}
	fn := mcol("Full name", "text", "fn")
	b := mtable("B", fn)
	b.in.ColumnMap = map[string]string{fn.ID.String(): name.ID.String()}
	for i := 0; i < 3; i++ {
		b.rows = append(b.rows, map[string]interface{}{"fn": "new"})
	}
	p := &mergePlan{req: dto.MergeTablesRequest{Kind: dto.MergeKindRows}, baseTbl: a, incoming: []*mergeTable{b}, rowsMap: map[*mergeTable]map[string]*mergeField{}}
	p.baseFields()
	p.rowsMap[b] = p.mapMergeColumns(b, map[string]*mergeField{})
	pv := p.preview()
	if len(pv.Result.SampleRows) != 15 || pv.Result.SampleRowTables[0] != "A" || pv.Result.SampleRowTables[11] != "A" || pv.Result.SampleRowTables[12] != "B" {
		t.Fatalf("tables = %v", pv.Result.SampleRowTables)
	}
	if pv.Result.SampleRows[0][name.ID.String()] != "old" || pv.Result.SampleRows[14][name.ID.String()] != "new" {
		t.Fatalf("rows = %v", pv.Result.SampleRows)
	}
}

func TestMergeNeedsExactlyTwoTables(t *testing.T) {
	for _, n := range []int{0, 1, 3} {
		p := &mergePlan{req: dto.MergeTablesRequest{Tables: make([]dto.MergeTableInput, n)}}
		_ = tableManagementService{}.loadMergeTables(context.Background(), "public", p)
		if len(p.errors) == 0 || !strings.Contains(p.errors[0], "exactly two") {
			t.Fatalf("%d tables: expected the two-table error, got %v", n, p.errors)
		}
	}
}

func TestMergeSystemPairsStampsNewTimes(t *testing.T) {
	cols := []dto.ColumnResponse{mcol("x", "text", "created_time"), mcol("x", "text", "last_modified_time"), mcol("x", "text", "created_by")}
	target := dto.TableResponse{Columns: cols}
	from, to := systemPairs(cols, target)
	got := strings.Join(from, ",") + "|" + strings.Join(to, ",")
	if !strings.Contains(got, `"created_by"`) || strings.Count(got, "clock_timestamp()") != 2 || strings.Contains(strings.Join(from, ","), `"created_time"`) {
		t.Fatalf("pairs = %s", got)
	}
}

// customers (ids 1..4, "cid" 101..104) and orders ("oid": 103, 101, 101, 105)
func joinSetup(newTable bool, unmatched string, m *dto.MergeMatch) (*mergePlan, *mergeTable, *mergeTable, dto.ColumnResponse, dto.ColumnResponse) {
	id, name := mcol("ID", "number", "cid"), mcol("Name", "text", "name")
	base := mtable("Customers", id, name)
	for i := 0; i < 4; i++ {
		base.rows = append(base.rows, map[string]interface{}{"cid": 101 + i, "name": fmt.Sprintf("n%d", i)})
		base.ids = append(base.ids, fmt.Sprint(i+1))
	}
	oid, plan := mcol("Cust_ID", "number", "oid"), mcol("Plan", "text", "plan")
	b := mtable("Orders", oid, plan)
	for i, v := range []int{103, 101, 101, 105} {
		b.rows = append(b.rows, map[string]interface{}{"id": int64(10 + i), "oid": v, "plan": fmt.Sprintf("p%d", i)})
	}
	p := &mergePlan{req: dto.MergeTablesRequest{Kind: dto.MergeKindColumns, NewTableTitle: "J", Unmatched: unmatched, Match: m}, baseTbl: base, incoming: []*mergeTable{b}, newTable: newTable,
		brought: map[*mergeTable]map[string]*mergeField{}}
	p.baseFields()
	return p, base, b, id, oid
}

func pairsOf(p *mergePlan) string {
	var out []string
	for _, pr := range p.pairs {
		base, inc := "-", "-"
		if pr.hasBase {
			base = fmt.Sprint(pr.baseID)
		}
		if pr.inc != nil {
			inc = fmt.Sprint(pr.inc["id"])
		}
		out = append(out, base+":"+inc)
	}
	return strings.Join(out, " ")
}

func TestMergePairsByPositionIsTheDefault(t *testing.T) {
	p, base, b, _, _ := joinSetup(true, "", nil)
	tableManagementService{}.planMatch(p, base, b)
	if pairsOf(p) != "1:10 2:11 3:12 4:13" || len(p.errors) != 0 || len(p.warnings) != 0 {
		t.Fatalf("pairs=%s errors=%v warnings=%v", pairsOf(p), p.errors, p.warnings)
	}
	// the other table longer: its extra rows are used only by "all"
	b.rows = append(b.rows, map[string]interface{}{"id": int64(14), "oid": 1, "plan": "x"})
	p, base, b, _, _ = joinSetup(true, dto.MergeUnmatchedAll, nil)
	b.rows = append(b.rows, map[string]interface{}{"id": int64(14), "oid": 1, "plan": "x"})
	tableManagementService{}.planMatch(p, base, b)
	if pairsOf(p) != "1:10 2:11 3:12 4:13 -:14" {
		t.Fatalf("pairs = %s", pairsOf(p))
	}
	p, base, b, _, _ = joinSetup(true, dto.MergeUnmatchedDrop, nil)
	b.rows = b.rows[:2]
	tableManagementService{}.planMatch(p, base, b)
	if pairsOf(p) != "1:10 2:11" {
		t.Fatalf("pairs = %s", pairsOf(p))
	}
}

func TestMergeJoinOnColumnLeftInnerFull(t *testing.T) {
	for _, c := range []struct{ unmatched, want string }{
		{"", "1:11 1:12 2:- 3:10 4:-"},
		{dto.MergeUnmatchedKeep, "1:11 1:12 2:- 3:10 4:-"},
		{dto.MergeUnmatchedDrop, "1:11 1:12 3:10"},
		{dto.MergeUnmatchedAll, "1:11 1:12 2:- 3:10 4:- -:13"},
	} {
		p, base, b, id, oid := joinSetup(true, c.unmatched, nil)
		p.req.Match = &dto.MergeMatch{Mode: dto.MergeMatchColumn, BaseColumnID: id.ID.String(), ColumnID: oid.ID.String()}
		tableManagementService{}.planMatch(p, base, b)
		if len(p.errors) != 0 || pairsOf(p) != c.want {
			t.Fatalf("%q: errors=%v pairs=%s want %s", c.unmatched, p.errors, pairsOf(p), c.want)
		}
	}
}

func TestMergeJoinOnColumnChecks(t *testing.T) {
	// into an existing table a repeated value is an error: the table cannot get more rows
	p, base, b, id, oid := joinSetup(false, "", nil)
	p.req.Match = &dto.MergeMatch{Mode: dto.MergeMatchColumn, BaseColumnID: id.ID.String(), ColumnID: oid.ID.String()}
	tableManagementService{}.planMatch(p, base, b)
	if !hasError(p, "has 2 rows with the value “101”") {
		t.Fatalf("errors = %v", p.errors)
	}
	// both columns are needed
	p, base, b, id, _ = joinSetup(true, "", nil)
	p.req.Match = &dto.MergeMatch{Mode: dto.MergeMatchColumn, BaseColumnID: id.ID.String()}
	tableManagementService{}.planMatch(p, base, b)
	if !hasError(p, "Choose the columns that match") {
		t.Fatalf("errors = %v", p.errors)
	}
	// different types
	p, base, b, id, _ = joinSetup(true, "", nil)
	p.req.Match = &dto.MergeMatch{Mode: dto.MergeMatchColumn, BaseColumnID: id.ID.String(), ColumnID: b.user[1].ID.String()}
	tableManagementService{}.planMatch(p, base, b)
	if !hasError(p, "the column types are different") {
		t.Fatalf("errors = %v", p.errors)
	}
	// a column that does not exist
	p, base, b, _, _ = joinSetup(true, "", nil)
	p.req.Match = &dto.MergeMatch{Mode: dto.MergeMatchColumn, BaseColumnID: "x", ColumnID: "y"}
	tableManagementService{}.planMatch(p, base, b)
	if !hasError(p, "does not exist") {
		t.Fatalf("errors = %v", p.errors)
	}
	// a link column cannot be matched
	p, base, b, _, oid = joinSetup(true, "", nil)
	link := mcol("Orders", "links", "ord")
	base.user = append(base.user, link)
	p.req.Match = &dto.MergeMatch{Mode: dto.MergeMatchColumn, BaseColumnID: link.ID.String(), ColumnID: oid.ID.String()}
	tableManagementService{}.planMatch(p, base, b)
	if !hasError(p, "is a link field and cannot be used to match rows") {
		t.Fatalf("errors = %v", p.errors)
	}
}

func TestMergePreviewColumnsJoin(t *testing.T) {
	p, base, b, id, oid := joinSetup(true, dto.MergeUnmatchedAll, nil)
	p.req.Match = &dto.MergeMatch{Mode: dto.MergeMatchColumn, BaseColumnID: id.ID.String(), ColumnID: oid.ID.String()}
	tableManagementService{}.planMatch(p, base, b)
	p.rowCount = len(p.pairs)
	pv := p.preview()
	if len(pv.Result.SampleRows) != 6 || pv.Result.SampleRowTables[0] != "Customers" || pv.Result.SampleRowTables[5] != "Orders" {
		t.Fatalf("tables = %v", pv.Result.SampleRowTables)
	}
	var planKey string
	for _, c := range pv.Result.Columns {
		if c.Title == "Plan" {
			planKey = c.ID
		}
	}
	if pv.Result.SampleRows[0][planKey] != "p1" || pv.Result.SampleRows[1][planKey] != "p2" || pv.Result.SampleRows[2][planKey] != nil || pv.Result.SampleRows[5][planKey] != "p3" {
		t.Fatalf("rows = %v", pv.Result.SampleRows)
	}
	// the row that only the other table has shows nothing of the base table
	if pv.Result.SampleRows[5][pv.Result.Columns[1].ID] != nil {
		t.Fatalf("base values in an unmatched row: %v", pv.Result.SampleRows[5])
	}
}
