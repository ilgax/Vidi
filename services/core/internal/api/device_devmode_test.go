package api

import "core/internal/security"

func testDeviceToken(id, secret string) string { return security.GenerateDeviceToken(id, secret) }
