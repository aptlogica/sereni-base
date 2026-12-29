package step1a_test

import (
	"context"

	"github.com/aptlogica/sereni-base/internal/platform"
)

// openAccess takes any key as a secret key that may change the schema: these tests are not about keys
type openAccess struct {
	platform.AppLogin
	platform.AppUsers
	platform.People
}

func (openAccess) OriginAllowed(context.Context, string, string, string) (bool, error) {
	return true, nil
}

func (openAccess) CheckKey(context.Context, string, string, string) (platform.KeyAccess, bool, error) {
	return platform.KeyAccess{Secret: true, SchemaWrite: true}, true, nil
}

func (openAccess) AuthorizeFile(context.Context, string, string, string, string, string) (platform.FileAccess, error) {
	return platform.FileAccess{}, nil
}

func (openAccess) Authorize(context.Context, string, string, string, string, string) (platform.RecordAccess, error) {
	return platform.RecordAccess{}, nil
}
