package services

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/internal/services/interfaces"
	"github.com/google/uuid"
)

func TestNewTableTitle(t *testing.T) {
	long := strings.Repeat("é", 50)
	cases := []struct {
		name, asked, source, word string
		existing                  []string
		want, problem             string
	}{
		{"first", "", "Projects", newTableWordSplit, []string{"Projects"}, "Projects – split 1", ""},
		{"first merge", "  ", "Projects", newTableWordMerge, []string{"Projects – split 1"}, "Projects – merged 1", ""},
		{"next", "", "Projects", newTableWordSplit, []string{"Projects – split 1", "Projects – split 2"}, "Projects – split 3", ""},
		{"fills a gap", "", "Projects", newTableWordSplit, []string{"Projects – split 1", "Projects – split 3"}, "Projects – split 2", ""},
		{"any case and spaces", "", "Projects", newTableWordSplit, []string{" PROJECTS – SPLIT 1 "}, "Projects – split 2", ""},
		{"long source is cut, the number is not", "", long, newTableWordSplit, []string{strings.Repeat("é", 40) + " – split 1"}, strings.Repeat("é", 40) + " – split 2", ""},
		{"asked and free", " Churned ", "Projects", newTableWordSplit, []string{"Projects"}, "Churned", ""},
		{"asked and taken", " customers ", "Projects", newTableWordSplit, []string{"Customers"}, "customers", "A table with this name already exists."},
		{"3 characters", "abc", "Projects", newTableWordSplit, nil, "abc", ""},
		{"2 characters", "ab", "Projects", newTableWordSplit, nil, "ab", "The name of the new table must have at least 3 characters."},
		{"50 characters", long, "Projects", newTableWordSplit, nil, long, ""},
		{"51 characters", long + "é", "Projects", newTableWordSplit, nil, long + "é", "The name of the new table is longer than 50 characters."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, problem := newTableTitle(c.asked, c.source, c.word, c.existing)
			if got != c.want || problem != c.problem {
				t.Fatalf("got %q, %q; want %q, %q", got, problem, c.want, c.problem)
			}
			if c.problem == "" && len([]rune(got)) > newTableTitleMax {
				t.Fatalf("%q is longer than %d characters", got, newTableTitleMax)
			}
		})
	}
}

var errStop = errors.New("stop")

// titleModels is a base whose table names are set by the test. Create notes the name and stops there. Any other method
// panics, which shows that a name-only preview reads nothing else.
type titleModels struct {
	interfaces.ModelService
	source  tenant.Model
	titles  []string
	listErr error
	created string
}

func (m *titleModels) GetModelByID(context.Context, string, string) (tenant.Model, error) {
	return m.source, nil
}
func (m *titleModels) GetModelByBaseID(context.Context, string, string) ([]tenant.Model, error) {
	out := []tenant.Model{m.source}
	for _, t := range m.titles {
		out = append(out, tenant.Model{Title: t})
	}
	return out, m.listErr
}
func (m *titleModels) Create(_ context.Context, in dto.ModelInsertion, _ string) (tenant.Model, error) {
	m.created = in.Title
	return tenant.Model{}, errStop
}

func titleService(titles ...string) (tableManagementService, *titleModels) {
	m := &titleModels{source: tenant.Model{ID: uuid.New(), BaseID: uuid.New(), Title: "Projects"}, titles: titles}
	return tableManagementService{modelService: m}, m
}

func TestNameOnlyPreviews(t *testing.T) {
	s, m := titleService("Projects – split 1", "Projects – merged 1", "Sales")
	ctx, id := context.Background(), m.source.ID.String()
	split := func(title string) (string, []string) {
		out, err := s.PreviewSplitTable(ctx, "sc", id, dto.SplitTableRequest{Kind: dto.SplitKindRows, NewTableTitle: title, NameOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		return out.NewTable.Title, out.Errors
	}
	merge := func(title string) (string, []string) {
		out, err := s.PreviewMergeTables(ctx, "sc", id, dto.MergeTablesRequest{Kind: dto.MergeKindRows, NewTableTitle: title, NameOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		return out.Result.Title, out.Errors
	}
	taken := []string{"A table with this name already exists."}
	for _, c := range []struct {
		name  string
		call  func(string) (string, []string)
		asked string
		want  string
		errs  []string
	}{
		{"split, generated", split, "", "Projects – split 2", []string{}},
		{"split, taken", split, "sales", "sales", taken},
		{"split, free", split, "Leads", "Leads", []string{}},
		{"merge, generated", merge, "", "Projects – merged 2", []string{}},
		{"merge, taken", merge, "sales", "sales", taken},
		{"merge, free", merge, "Leads", "Leads", []string{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got, errs := c.call(c.asked); got != c.want || !slices.Equal(errs, c.errs) {
				t.Fatalf("got %q, %v; want %q, %v", got, errs, c.want, c.errs)
			}
		})
	}

	m.listErr = errStop
	if _, err := s.PreviewSplitTable(ctx, "sc", id, dto.SplitTableRequest{Kind: dto.SplitKindRows, NameOnly: true}); !errors.Is(err, errStop) {
		t.Fatalf("split: err = %v, want the read error", err)
	}
	if _, err := s.PreviewMergeTables(ctx, "sc", id, dto.MergeTablesRequest{Kind: dto.MergeKindRows, NameOnly: true}); !errors.Is(err, errStop) {
		t.Fatalf("merge: err = %v, want the read error", err)
	}
}

// Another user takes the name after the plan was made: a generated name moves on, a typed one is refused
func TestNameTakenBeforeTheTableIsMade(t *testing.T) {
	ctx := context.Background()
	t.Run("split", func(t *testing.T) {
		s, m := titleService("Projects – split 1", "Projects – split 2", "Leads")
		p := &splitPlan{model: m.source, title: "Projects – split 2"}
		if _, _, err := s.createSplitTable(ctx, "sc", p, "u"); !errors.Is(err, errStop) || m.created != "Projects – split 3" {
			t.Fatalf("created %q, err %v", m.created, err)
		}
		m.created = ""
		p.req.NewTableTitle = "Leads"
		_, _, err := s.createSplitTable(ctx, "sc", p, "u")
		var invalid *dto.SplitTableError
		if !errors.As(err, &invalid) || m.created != "" {
			t.Fatalf("created %q, err %v", m.created, err)
		}
	})
	t.Run("merge", func(t *testing.T) {
		s, m := titleService("Projects – merged 1", "Projects – merged 2", "Leads")
		p := &mergePlan{newTable: true, title: "Projects – merged 2", baseTbl: &mergeTable{model: m.source}}
		if _, _, err := s.prepareMergeTarget(ctx, "sc", "u", p); !errors.Is(err, errStop) || m.created != "Projects – merged 3" {
			t.Fatalf("created %q, err %v", m.created, err)
		}
		m.created = ""
		p.req.NewTableTitle = "Leads"
		_, _, err := s.prepareMergeTarget(ctx, "sc", "u", p)
		var invalid *dto.MergeTablesError
		if !errors.As(err, &invalid) || m.created != "" {
			t.Fatalf("created %q, err %v", m.created, err)
		}
	})
}
