package db

import _ "embed"

//go:embed ios_compliance.sql
var iosComplianceSchema string

//go:embed ios_compliance_observation_time.sql
var iosComplianceObservationTimeSchema string

//go:embed ios_app_remediation.sql
var iosAppRemediationSchema string
