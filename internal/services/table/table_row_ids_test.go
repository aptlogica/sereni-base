package services

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/aptlogica/go-postgres-rest/pkg"
	dbModels "github.com/aptlogica/go-postgres-rest/pkg/models"
	pgServices "github.com/aptlogica/go-postgres-rest/pkg/services/interfaces"
	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

const (
	uuidA = "0190f1a2-7b3c-7d4e-8f50-00000000000a"
	uuidB = "0190f1a2-7b3c-7d4e-8f50-00000000000b"
	uuidC = "0190f1a2-7b3c-7d4e-8f50-00000000000c"
)

// rowsTable is a table service that only returns rows
type rowsTable struct {
	pgServices.Table
	rows []map[string]interface{}
}

func (r rowsTable) GetTableData(string, dbModels.QueryParams) ([]map[string]interface{}, error) {
	return slices.Clone(r.rows), nil
}

func serviceWithRows(rows ...map[string]interface{}) tableManagementService {
	return tableManagementService{repo: &pkg.DatabaseService{TableService: rowsTable{rows: rows}}}
}

func TestRowIDText(t *testing.T) {
	for _, c := range []struct {
		in   interface{}
		want string
	}{
		{int64(7), "7"}, {7, "7"}, {float64(12345678), "12345678"}, {"7", "7"}, {[]byte("7"), "7"},
		{uuid.MustParse(uuidA), uuidA}, {uuidA, uuidA}, {nil, ""}, {" ", ""},
	} {
		if got, ok := rowIDText(c.in); got != c.want || ok != (c.want != "") {
			t.Fatalf("rowIDText(%T %v) = %q, %v", c.in, c.in, got, ok)
		}
	}
}

func TestRowIDsMustBeThereAndDiffer(t *testing.T) {
	if _, problem := rowIDs("A", []map[string]interface{}{{"id": int64(1)}, {"id": nil}}); !strings.Contains(problem, "have no Id") {
		t.Fatalf("problem = %q", problem)
	}
	if _, problem := rowIDs("A", []map[string]interface{}{{"id": uuidA}, {"id": uuidA}}); !strings.Contains(problem, "Every row needs its own") {
		t.Fatalf("problem = %q", problem)
	}
}

func TestCompareRowsKeepsTheOrderRowsWereAddedIn(t *testing.T) {
	at := func(m int) time.Time { return time.Date(2026, 1, 1, 0, m, 0, 0, time.UTC) }
	for name, rows := range map[string][]map[string]interface{}{
		"numbers, not as text":   {{"id": int64(2)}, {"id": int64(10)}},
		"uuids by time":          {{"id": uuidB, "created_time": at(1)}, {"id": uuidA, "created_time": at(2)}},
		"uuids of the same time": {{"id": uuidA, "created_time": at(1)}, {"id": uuidB, "created_time": at(1)}},
		"no time goes last":      {{"id": uuidB, "created_time": at(1)}, {"id": uuidA}},
	} {
		if compareRows(rows[0], rows[1]) >= 0 || compareRows(rows[1], rows[0]) <= 0 {
			t.Fatalf("%s: wrong order", name)
		}
	}
}

// a new table: its Id is a field that is not a system one
func newStyleColumns() (id, title dto.ColumnResponse) {
	return mcol("Id", "uuid", "id"), mcol("Title", "text", "title_1")
}

func TestSplitRowsPlanWithBothIDTypes(t *testing.T) {
	id, title := newStyleColumns()
	for name, ids := range map[string][]interface{}{
		"uuid":   {uuid.MustParse(uuidA), uuid.MustParse(uuidB)},
		"number": {int64(1), int64(2)},
	} {
		s := serviceWithRows(map[string]interface{}{"id": ids[0], "title_1": "aaa"}, map[string]interface{}{"id": ids[1], "title_1": "bbb"})
		p := &splitPlan{model: tenantModel("A"), live: []dto.ColumnResponse{id, title}, user: []dto.ColumnResponse{title}, req: dto.SplitTableRequest{
			Kind: dto.SplitKindRows, Filter: &dto.ExportTableFilter{Conditions: []dto.ExportFilterCondition{{Column: title.ID.String(), Operator: "is not equal", Value: "aaa"}}},
		}}
		if err := s.planRowSplit(context.Background(), "public", p); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(p.errors) != 0 || p.totalRows != 2 || p.matchedRows != 1 || !reflect.DeepEqual(p.ids, []string{fmt.Sprint(ids[1])}) {
			t.Fatalf("%s: errors %v, %d of %d rows, ids %v", name, p.errors, p.matchedRows, p.totalRows, p.ids)
		}
		if pv := p.preview(); pv.NewTable.RowCount != 1 || pv.NewTable.ColumnCount != 1 {
			t.Fatalf("%s: preview = %+v", name, pv.NewTable)
		}
	}
}

func TestSplitColumnsPlanCountsUUIDRows(t *testing.T) {
	_, title := newStyleColumns()
	phone := mcol("Phone", "text", "phone_1")
	keep := false
	s := serviceWithRows(map[string]interface{}{"id": uuidA}, map[string]interface{}{"id": uuidB})
	p := &splitPlan{model: tenantModel("A"), user: []dto.ColumnResponse{title, phone}, req: dto.SplitTableRequest{
		Kind: dto.SplitKindColumns, ColumnIDs: []string{phone.ID.String()}, RemoveFromSource: &keep,
	}}
	if err := s.planColumnSplit(context.Background(), "public", p); err != nil || len(p.errors) != 0 || p.expectedNewRows() != 2 {
		t.Fatalf("err %v, errors %v, %d rows", err, p.errors, p.expectedNewRows())
	}
}

func TestIDIsNotData(t *testing.T) {
	id, title := newStyleColumns()
	if isDataColumn(id) || !isDataColumn(title) {
		t.Fatal("the id is not data, the title is")
	}
	split := &splitPlan{live: []dto.ColumnResponse{id, title}, user: []dto.ColumnResponse{title}, req: dto.SplitTableRequest{ColumnIDs: []string{id.ID.String()}}}
	split.pickChosenColumns(false)
	if len(split.errors) != 1 || !strings.Contains(split.errors[0], "is the id of the rows") || len(split.chosen) != 0 {
		t.Fatalf("errors = %v", split.errors)
	}
	// the merge window sends the id along with the other columns
	tb := &mergeTable{live: []dto.ColumnResponse{id, title}, user: []dto.ColumnResponse{title}, in: dto.MergeTableInput{ColumnIDs: []string{id.ID.String(), title.ID.String()}}}
	merge := &mergePlan{baseTbl: tb, newTable: true}
	tableManagementService{}.pickMergeColumns(merge, tb)
	if len(merge.errors) != 0 || len(tb.chosen) != 1 || tb.chosen[0].Title != "Title" {
		t.Fatalf("errors %v, chosen %v", merge.errors, tb.chosen)
	}
	// but rows can be matched on it
	if got := tb.matchColumns(); len(got) != 2 {
		t.Fatalf("match columns = %v", got)
	}
}

func TestReadMergeRowsWithUUIDs(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s := serviceWithRows(
		map[string]interface{}{"id": uuid.MustParse(uuidA), "created_time": at.Add(time.Hour)},
		map[string]interface{}{"id": uuid.MustParse(uuidB), "created_time": at})
	p, tb := &mergePlan{}, mtable("A")
	if err := s.readMergeRows("public", p, tb, false); err != nil || len(p.errors) != 0 {
		t.Fatalf("err %v, errors %v", err, p.errors)
	}
	if !reflect.DeepEqual(tb.ids, []string{uuidB, uuidA}) {
		t.Fatalf("ids = %v", tb.ids)
	}
}

func mockService(t *testing.T) (tableManagementService, sqlmock.Sqlmock) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return tableManagementService{repo: &pkg.DatabaseService{DB: db}}, mock
}

func expectIDType(mock sqlmock.Sqlmock, table, idType string) {
	mock.ExpectQuery("SELECT format_type").WithArgs(table, "id").WillReturnRows(sqlmock.NewRows([]string{"t"}).AddRow(idType))
}

func TestCopySplitDataKeepsUUIDs(t *testing.T) {
	s, mock := mockService(t)
	expectIDType(mock, `"public"."src"`, "uuid")
	expectIDType(mock, `"public"."dst"`, "uuid")
	mock.ExpectExec(`INSERT INTO "public"."dst"`).WithArgs(pq.Array([]string{uuidA, uuidB}), pq.Array([]string{uuidA, uuidB})).WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectQuery("SELECT COUNT").WillReturnRows(sqlmock.NewRows([]string{"n"}).AddRow(2))
	p := &splitPlan{model: tenant.Model{Alias: "src"}, ids: []string{uuidA, uuidB}, req: dto.SplitTableRequest{Kind: dto.SplitKindRows}}
	if n, err := s.copySplitData(p, "public", "dst", nil); err != nil || n != 2 {
		t.Fatalf("n = %d, err = %v", n, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestInsertRowsNotesTheNewIDs(t *testing.T) {
	s, mock := mockService(t)
	expectIDType(mock, `"public"."src"`, "uuid")
	expectIDType(mock, `"public"."dst"`, "bigint")
	mock.ExpectQuery(`INSERT INTO "public"."dst"`).WithArgs(pq.Array([]string{uuidA, uuidB})).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("8").AddRow("9"))
	p := &mergePlan{}
	target := dto.TableResponse{Model: dto.ModelResponse{Alias: "dst"}}
	if err := s.insertRows("public", p, &mergeTable{model: tenant.Model{Alias: "src"}, ids: []string{uuidA, uuidB}}, target, []string{`"a"`}, []string{`"b"`}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p.insertedIDs, []string{"8", "9"}) {
		t.Fatalf("ids = %v", p.insertedIDs)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// TestRowIDsOnPostgres runs the statements of split and merge on a real database. It works in temporary tables only.
// Set TEST_POSTGRES_DSN to run it.
func TestRowIDsOnPostgres(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN is not set")
	}
	const number, newID = "bigserial PRIMARY KEY", "uuid PRIMARY KEY DEFAULT gen_random_uuid()"
	for _, srcID := range []string{number, newID} {
		for _, otherID := range []string{number, newID} {
			t.Run(strings.Fields(srcID)[0]+" and "+strings.Fields(otherID)[0], func(t *testing.T) {
				db, err := sql.Open("postgres", dsn)
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				db.SetMaxOpenConns(1) // temporary tables belong to one connection
				run := func(q string) {
					t.Helper()
					if _, err := db.Exec(q); err != nil {
						t.Fatalf("%s: %v", q, err)
					}
				}
				s := tableManagementService{repo: &pkg.DatabaseService{DB: db}}
				list := func(q string) string {
					t.Helper()
					out, err := s.queryTexts(q)
					if err != nil {
						t.Fatalf("%s: %v", q, err)
					}
					return strings.Join(out, " ")
				}
				run("CREATE TEMP TABLE src (id " + srcID + ", created_time timestamp, name text)")
				run("CREATE TEMP TABLE other (id " + otherID + ", created_time timestamp, plan text, added text)")
				run("CREATE TEMP TABLE dst (id " + newID + ", created_time timestamp, a text, b text)")
				run("INSERT INTO src (created_time, name) SELECT now() + n * interval '1 minute', 'n' || n FROM generate_series(1, 3) n ORDER BY n")
				run("INSERT INTO other (created_time, plan) SELECT now() + n * interval '1 minute', 'p' || n FROM generate_series(1, 2) n ORDER BY n")

				rowsOf := func(table string) (rows []map[string]interface{}, ids []string) {
					for _, id := range strings.Fields(list("SELECT id::text FROM " + table + " ORDER BY created_time")) {
						rows, ids = append(rows, map[string]interface{}{"id": id}), append(ids, id)
					}
					return rows, ids
				}
				name, plan, created := mcol("Name", "text", "name"), mcol("Plan", "text", "plan"), mcol("Created", "datetime", "created_time")
				_, srcIDs := rowsOf("src")

				// split: the rows are copied, then taken out of the source
				sp := &splitPlan{model: tenant.Model{Alias: "src"}, live: []dto.ColumnResponse{created, name}, chosen: []dto.ColumnResponse{name},
					ids: srcIDs[1:], req: dto.SplitTableRequest{Kind: dto.SplitKindRows}}
				if n, err := s.copySplitData(sp, "pg_temp", "dst", map[string]string{"created_time": "created_time", "name": "a"}); err != nil || n != 2 {
					t.Fatalf("split copied %d rows: %v", n, err)
				}
				if got := list("SELECT a FROM dst ORDER BY created_time, id"); got != "n2 n3" {
					t.Fatalf("split rows = %s", got)
				}
				if same := list("SELECT count(*)::text FROM dst JOIN src ON dst.id::text = src.id::text"); (same == "2") != (srcID == newID) {
					t.Fatalf("%s rows kept their id", same)
				}
				if err := s.removeSplitOff(context.Background(), "pg_temp", &splitPlan{model: sp.model, ids: srcIDs[2:], req: sp.req}); err != nil {
					t.Fatal(err)
				}
				if got := list("SELECT name FROM src ORDER BY created_time"); got != "n1 n2" {
					t.Fatalf("left in the source: %s", got)
				}

				base, inc := mtable("Src", name), mtable("Other", plan)
				base.model.Alias, inc.model.Alias = "src", "other"
				base.rows, base.ids = rowsOf("src")
				inc.rows, inc.ids = rowsOf("other")
				newTarget := dto.TableResponse{Model: dto.ModelResponse{Alias: "dst"}, Columns: []dto.ColumnResponse{created}}
				fa := &mergeField{key: name.ID.String(), columnName: "a"}

				// merge rows into a new table: one table after the other
				run("DELETE FROM dst")
				p := &mergePlan{newTable: true, baseTbl: base, incoming: []*mergeTable{inc}, fields: []*mergeField{fa},
					rowsMap: map[*mergeTable]map[string]*mergeField{inc: {plan.ID.String(): fa}}}
				if err := s.copyMergedRows(context.Background(), "pg_temp", p, newTarget); err != nil {
					t.Fatal(err)
				}
				if got := list("SELECT a FROM dst ORDER BY id"); got != "n1 n2 p1 p2" {
					t.Fatalf("merged rows = %s", got)
				}

				// merge rows into the existing other table, then undo it
				p = &mergePlan{baseTbl: inc, incoming: []*mergeTable{base}, rowsMap: map[*mergeTable]map[string]*mergeField{base: {name.ID.String(): {columnName: "plan"}}}}
				target := dto.TableResponse{Model: dto.ModelResponse{Alias: "other"}, Columns: []dto.ColumnResponse{created}}
				if err := s.copyMergedRows(context.Background(), "pg_temp", p, target); err != nil {
					t.Fatal(err)
				}
				if got := list("SELECT count(*)::text FROM other"); got != "4" || len(p.insertedIDs) != 2 {
					t.Fatalf("%s rows, added %v", got, p.insertedIDs)
				}
				if err := s.deleteRowsByID("pg_temp", "other", p.insertedIDs); err != nil {
					t.Fatal(err)
				}
				if got := list("SELECT plan FROM other ORDER BY created_time"); got != "p1 p2" {
					t.Fatalf("after the undo: %s", got)
				}

				// merge columns: pairs with both rows, a repeated base row, and a row missing on either side
				p = &mergePlan{newTable: true, baseTbl: base, incoming: []*mergeTable{inc}, fields: []*mergeField{fa},
					brought: map[*mergeTable]map[string]*mergeField{inc: {plan.ID.String(): {columnName: "b"}}},
					pairs: []mergePair{{baseID: base.ids[0], hasBase: true, inc: inc.rows[1]}, {baseID: base.ids[0], hasBase: true, inc: inc.rows[0]},
						{baseID: base.ids[1], hasBase: true}, {inc: inc.rows[0]}}}
				run("DELETE FROM dst")
				if err := s.copyMergedColumns(context.Background(), "pg_temp", p, newTarget); err != nil {
					t.Fatal(err)
				}
				if got := list("SELECT coalesce(a, '-') || ':' || coalesce(b, '-') FROM dst ORDER BY id"); got != "n1:p2 n1:p1 n2:- -:p1" {
					t.Fatalf("merged columns = %s", got)
				}

				// merge columns into an existing table
				p = &mergePlan{baseTbl: inc, incoming: []*mergeTable{base}, brought: map[*mergeTable]map[string]*mergeField{base: {name.ID.String(): {columnName: "added"}}},
					pairs: []mergePair{{baseID: inc.ids[0], hasBase: true, inc: base.rows[1]}, {baseID: inc.ids[1], hasBase: true}}}
				if err := s.copyMergedColumns(context.Background(), "pg_temp", p, target); err != nil {
					t.Fatal(err)
				}
				if got := list("SELECT plan || ':' || coalesce(added, '-') FROM other ORDER BY created_time"); got != "p1:n2 p2:-" {
					t.Fatalf("filled columns = %s", got)
				}
			})
		}
	}
}
