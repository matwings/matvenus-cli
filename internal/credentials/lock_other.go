//go:build !linux && !darwin && !windows

package credentials

import (
	"context"
	"os"

	"github.com/matwings/matvenus-cli/internal/api"
)

func lock(context.Context, *os.Root, string) (func(), *api.Error) { return nil, failure() }
