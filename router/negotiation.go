package router

import (
	"mime"
	"sort"
	"strconv"
	"strings"
)

type mediaRange struct {
	value string
	q     float64
	order int
}

func negotiate(accept string, offered ...string) string {
	if len(offered) == 0 {
		return ""
	}
	if strings.TrimSpace(accept) == "" {
		return offered[0]
	}

	ranges := parseAccept(accept)
	for _, candidate := range ranges {
		for _, offer := range offered {
			if mediaMatches(candidate.value, offer) {
				return offer
			}
		}
	}
	return ""
}

func parseAccept(header string) []mediaRange {
	parts := strings.Split(header, ",")
	ranges := make([]mediaRange, 0, len(parts))

	for i, raw := range parts {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}

		value, params, err := mime.ParseMediaType(raw)
		if err != nil {
			continue
		}

		q := 1.0
		if qRaw, ok := params["q"]; ok {
			parsed, err := strconv.ParseFloat(qRaw, 64)
			if err != nil || parsed < 0 || parsed > 1 {
				continue
			}
			q = parsed
		}
		if q == 0 {
			continue
		}

		ranges = append(ranges, mediaRange{value: value, q: q, order: i})
	}

	sort.SliceStable(ranges, func(i, j int) bool {
		if ranges[i].q == ranges[j].q {
			return specificity(ranges[i].value) > specificity(ranges[j].value)
		}
		return ranges[i].q > ranges[j].q
	})

	return ranges
}

func specificity(mediaType string) int {
	switch {
	case mediaType == "*/*":
		return 0
	case strings.HasSuffix(mediaType, "/*"):
		return 1
	default:
		return 2
	}
}

func mediaMatches(accepted, offered string) bool {
	accepted = strings.ToLower(strings.TrimSpace(accepted))
	offered = strings.ToLower(strings.TrimSpace(offered))

	if accepted == "*/*" || accepted == offered {
		return true
	}

	slash := strings.IndexByte(accepted, '/')
	if slash < 0 {
		return false
	}

	return strings.HasSuffix(accepted, "/*") &&
		strings.HasPrefix(offered, accepted[:slash+1])
}
