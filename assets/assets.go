// Package assets holds the files that are built into the program.
package assets

import _ "embed"

//go:embed fixer.md
var Prompt string

//go:embed lib.sh
var Lib string

//go:embed upgrade.sh
var UpgradeLib string

//go:embed host.toml
var HostConfig string

//go:embed runbook.md
var Runbook string

//go:embed fixus.service
var Service string

//go:embed fixus.timer
var Timer string

//go:embed migrate.sh
var MigrateLib string

//go:embed VERSION
var Version string
