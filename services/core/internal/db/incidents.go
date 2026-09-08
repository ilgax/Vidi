package db

import _ "embed"

//go:embed incidents.sql
var incidentSchema string
