// Package transport records the production authentication delivery gate.
package transport

import "errors"

const Blocker = "apple_identity_delivery_unresolved"

func CheckDelivery() error { return errors.New(Blocker) }
