package api

const (
	pinnedCategoryDatasetVersion  = "blocklistproject-ee3bdbaddf49"
	pinnedCategoryDatasetRevision = "ee3bdbaddf49c756cf3340bb2e6a9dee5282d1c6"
	pinnedCategoryFeedBaseURL     = "https://raw.githubusercontent.com/blocklistproject/Lists/" + pinnedCategoryDatasetRevision + "/alt-version/"
)

type pinnedCategoryFeed struct {
	sha256 string
	count  int
}

var pinnedCategoryFeeds = map[string]pinnedCategoryFeed{
	"abuse":      {sha256: "3c9e9dd917b901fb91efaa3b1b4830e4860b0a70721aa93edf78be03b086ddd7", count: 435045},
	"crypto":     {sha256: "ff6cd51fbc60d558aa242e2a38ac4be1219a06bd1641b8f9322440c009b647fc", count: 1272},
	"fraud":      {sha256: "1021fd496db5d89650089e430d3d8fb9c5b2abf69a6245f65a33b217c41c503f", count: 256184},
	"malware":    {sha256: "58e8dfc48ef78cff61c925f6e49f9989a7b609afd9d2330d86b4cba90641b90b", count: 2655495},
	"phishing":   {sha256: "fe48504cad11b592353e4f4412826967e109e28a4de1266202543481e4c7e967", count: 190191},
	"ransomware": {sha256: "6de3fb46da3bba95f8d7eb4149ea7ceeeb06891b7b7035fe74fc24e716aa2a48", count: 1904},
	"redirect":   {sha256: "39097e6664ae9a6b5cfaae3132242b9bb9ef04a83ad0a4fdf19c12ec4e50c423", count: 108674},
	"scam":       {sha256: "3afe134239341c6fd68d62f8656f744f6a02e9f35c935a1cec9bc46c4690fade", count: 8527},
	"drugs":      {sha256: "5d129e455d107da1cefb899bcd6601ec96ac31fd7bdc58175f235799fb0fa462", count: 26023},
	"gambling":   {sha256: "25a78dfe5f68dded2f52e8c6eb711a6693750d8bc7bde750ecc6044b04c66888", count: 278856},
	"piracy":     {sha256: "9091fe2043f0320014853f3a6bf2caca03123ff8b534f24adfe6bdb131e3efed", count: 2154},
	"porn":       {sha256: "5e876678921406025032ac6fa9908cfce98216f6af0f7c0cd8e74a334b232dd4", count: 953166},
	"torrent":    {sha256: "0a0ea33604093acb155e8bd07c2ca99e79c0c86a75d225908fabc104990adfd3", count: 2620},
	"facebook":   {sha256: "857de7e7d9a38a25387352e8a1c85f3db0aa239ce52f5e95ac841d563f1996ac", count: 22361},
	"tiktok":     {sha256: "534e65af8933d6605272ba395df6e44f52c4e54158f34bdbf55c3f08734105ce", count: 3722},
	"twitter":    {sha256: "50f1dd1f38d0584c0e90877220dba8d7b4dde22e11d42a88c5c674bdc73f77b4", count: 1193},
	"ads":        {sha256: "a35dc2d15d13104f26f8d7b3be19d1205b2c7977071f5ddc6794bdceca53feac", count: 233990},
	"tracking":   {sha256: "09249af65f6ead4bfa04987b23fafaa0ebdbb922eec9eeba8f043074674fe011", count: 143866},
}

func pinnedCategoryDatasetMetadata(id string) categoryDataset {
	feed, ok := pinnedCategoryFeeds[id]
	if !ok {
		return categoryDataset{}
	}
	return categoryDataset{
		Version:     pinnedCategoryDatasetVersion,
		Revision:    pinnedCategoryDatasetRevision,
		URL:         pinnedCategoryFeedBaseURL + id + "-nl.txt",
		SHA256:      feed.sha256,
		DomainCount: feed.count,
		License:     "Unlicense",
	}
}
