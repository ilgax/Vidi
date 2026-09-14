package db

import _ "embed"

//go:embed incidents.sql
var incidentSchema string

//go:embed incidents_review.sql
var incidentReviewSchema string

//go:embed blackbox.sql
var blackboxSchema string
