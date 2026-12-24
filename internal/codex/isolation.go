package codex

import (
	"os"

	"github.com/Eleanor1018/NoraAPI/internal/clihome"
)

func lockHome() (*os.File, error) { return clihome.Lock(os.Getenv("CODEX_HOME")) }
