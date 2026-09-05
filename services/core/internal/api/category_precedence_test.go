package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type categoryPolicyTestRows struct {
	MockRows
}

func (rows *categoryPolicyTestRows) Scan(dest ...any) error {
	row := rows.data[rows.current-1]
	*(dest[0].(*string)) = row[0].(string)
	*(dest[1].(**uuid.UUID)) = row[1].(*uuid.UUID)
	*(dest[2].(*bool)) = row[2].(bool)
	*(dest[3].(*bool)) = row[3].(bool)
	*(dest[4].(*bool)) = row[4].(bool)
	return nil
}

func TestCategoryResponseKeepsEditableRuleAndDeveloperEffectiveMode(t *testing.T) {
	for _, actorRole := range []string{"teacher", "dev"} {
		for _, developerEnabled := range []bool{false, true} {
			for _, developerPresent := range []bool{false, true} {
				for _, developerFirst := range []bool{false, true} {
					t.Run(fmt.Sprintf("actor=%s/dev_on=%v/present=%v/first=%v", actorRole, developerEnabled, developerPresent, developerFirst), func(t *testing.T) {
						teacherID, developerID, studentID := uuid.New(), uuid.New(), uuid.New()
						actorID := teacherID
						if actorRole == "dev" {
							actorID = developerID
						}
						data := [][]any{
							{"gambling", (*uuid.UUID)(nil), false, actorRole == "teacher", false},
							{"gambling", &studentID, !developerEnabled, actorRole == "teacher", false},
						}
						if developerPresent {
							developerRow := []any{"gambling", &studentID, developerEnabled, actorRole == "dev", true}
							if developerFirst {
								data = append([][]any{developerRow}, data...)
							} else {
								data = append(data, developerRow)
							}
						}
						oldPool := db.Pool
						db.Pool = &MockDB{
							queryRowScanFn: func(dest ...any) error {
								*dest[0].(*uuid.UUID) = teacherID
								return nil
							},
							QueryFunc: func(_ context.Context, _ string, args ...any) (pgx.Rows, error) {
								if len(args) != 2 || args[0] != actorID || args[1] != studentID {
									t.Fatalf("category query lost the actor or selected student: %v", args)
								}
								return &categoryPolicyTestRows{MockRows: MockRows{data: data}}, nil
							},
						}
						t.Cleanup(func() { db.Pool = oldPool })
						req := withTeacher(httptest.NewRequest(http.MethodGet, "/api/teacher/categories?student_id="+studentID.String(), nil), teacherCtx{ID: actorID, Role: actorRole})
						rec := httptest.NewRecorder()
						HandleTeacherListCategories(rec, req)
						if rec.Code != http.StatusOK {
							t.Fatalf("category list failed: %d %s", rec.Code, rec.Body.String())
						}
						var response struct {
							Data []categoryResponse `json:"data"`
						}
						if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
							t.Fatal(err)
						}
						wantStudent, wantEffective := categoryMode(!developerEnabled), categoryMode(!developerEnabled)
						wantDeveloper := ""
						if actorRole == "dev" {
							wantStudent = "inherit"
							if developerPresent {
								wantStudent = categoryMode(developerEnabled)
							}
						}
						if developerPresent {
							wantDeveloper = categoryMode(developerEnabled)
							wantEffective = wantDeveloper
						}
						for _, category := range response.Data {
							if category.ID != "gambling" {
								continue
							}
							if category.GlobalMode != "off" || category.StudentMode != wantStudent || category.EffectiveMode != wantEffective || category.DeveloperMode != wantDeveloper {
								t.Fatalf("incorrect category modes: %+v; want student=%s effective=%s developer=%s", category, wantStudent, wantEffective, wantDeveloper)
							}
							return
						}
						t.Fatal("category missing from response")
					})
				}
			}
		}
	}
}
