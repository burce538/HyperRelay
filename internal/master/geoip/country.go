// Package geoip maps public IP addresses to country or territory codes offline.
package geoip

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"io"
	"net/netip"
	"sync"

	"github.com/oschwald/maxminddb-golang/v2"
	"github.com/sirupsen/logrus"
)

//go:embed country.mmdb.gz
var countryData []byte

var database = sync.OnceValue(func() *maxminddb.Reader {
	reader, err := openCountryDatabase()
	if err != nil {
		logrus.WithError(err).Warn("无法加载节点地区数据库")
	}
	return reader
})

func openCountryDatabase() (*maxminddb.Reader, error) {
	compressed, err := gzip.NewReader(bytes.NewReader(countryData))
	if err != nil {
		return nil, err
	}
	defer compressed.Close()
	data, err := io.ReadAll(compressed)
	if err != nil {
		return nil, err
	}
	return maxminddb.OpenBytes(data)
}

func Country(ip netip.Addr) string {
	db := database()
	if db == nil {
		return ""
	}
	var code string
	if err := db.Lookup(ip).DecodePath(&code, "country", "iso_code"); err != nil || len(code) != 2 || code == "ZZ" {
		return ""
	}
	return code
}
