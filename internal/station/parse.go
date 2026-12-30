package station

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var pattern = regexp.MustCompile(`^rtmp://([A-Za-z0-9.-]{1,253}:[1-9][0-9]{0,4})/([A-Za-z0-9_-]{1,128})/(0|[1-9][0-9]{0,8})$`)
var part = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

func Parse(addr string, list bool) ([]string, error) {
	invalid := fmt.Errorf("expected rtmp://domain:port/device/channel")
	if len(addr) > 540 {
		return nil, invalid
	}
	m := pattern.FindStringSubmatch(addr)
	if m == nil || !list && m[3] == "0" {
		return nil, invalid
	}
	host, p, _ := strings.Cut(m[1], ":")
	port, e := strconv.Atoi(p)
	if e != nil || port < 1 || port > 65535 {
		return nil, invalid
	}
	parts := strings.Split(host, ".")
	if len(parts) < 2 || strings.Trim(parts[len(parts)-1], "0123456789") == "" {
		return nil, invalid
	}
	for _, v := range parts {
		if !part.MatchString(v) {
			return nil, invalid
		}
	}
	return m, nil
}
