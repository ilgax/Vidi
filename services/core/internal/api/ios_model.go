package api

import "strings"

// appleHardwareModels is deliberately local and deterministic. Apple does not
// expose a network model lookup from DeviceInformation, and a stale remote
// lookup must never block enrollment or inventory persistence.
var appleHardwareModels = map[string]string{
	"iPhone12,1": "iPhone 11",
	"iPhone12,3": "iPhone 11 Pro",
	"iPhone12,5": "iPhone 11 Pro Max",
	"iPhone13,1": "iPhone 12 mini",
	"iPhone13,2": "iPhone 12",
	"iPhone13,3": "iPhone 12 Pro",
	"iPhone13,4": "iPhone 12 Pro Max",
	"iPhone14,5": "iPhone 13",
	"iPhone14,4": "iPhone 13 mini",
	"iPhone14,2": "iPhone 13 Pro",
	"iPhone14,3": "iPhone 13 Pro Max",
	"iPhone14,7": "iPhone 14",
	"iPhone14,8": "iPhone 14 Plus",
	"iPhone15,2": "iPhone 14 Pro",
	"iPhone15,3": "iPhone 14 Pro Max",
	"iPhone15,4": "iPhone 15",
	"iPhone15,5": "iPhone 15 Plus",
	"iPhone16,1": "iPhone 15 Pro",
	"iPhone16,2": "iPhone 15 Pro Max",
	"iPad11,6":   "iPad (8th generation)",
	"iPad12,1":   "iPad (9th generation)",
	"iPad13,1":   "iPad Air (4th generation)",
	"iPad13,2":   "iPad Air (4th generation)",
	"iPad13,4":   "iPad Pro 11-inch (3rd generation)",
	"iPad13,8":   "iPad Pro 12.9-inch (5th generation)",
	"iPad14,1":   "iPad mini (6th generation)",
	"iPad14,2":   "iPad mini (6th generation)",
}

// resolveIOSModel returns a friendly model name without making a network call.
// ProductName is Apple's hardware identifier for DeviceInformation; Model is
// commonly a retail part number and is only a last-resort display value.
func resolveIOSModel(productName, modelName, hardwareModel string) string {
	productName = strings.TrimSpace(productName)
	modelName = strings.TrimSpace(modelName)
	hardwareModel = strings.TrimSpace(hardwareModel)
	if model, ok := appleHardwareModels[productName]; ok {
		return model
	}
	if !genericAppleModel(productName) {
		return productName
	}
	if !genericAppleModel(modelName) {
		return modelName
	}
	if productName != "" {
		return productName
	}
	if modelName != "" {
		return modelName
	}
	return hardwareModel
}

func genericAppleModel(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "iphone", "ipad", "ipod", "ipod touch":
		return true
	default:
		return false
	}
}
