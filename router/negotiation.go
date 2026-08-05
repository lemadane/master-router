package router

import (
	"mime"
	"sort"
	"strconv"
	"strings"
)

type mediaRange struct {
	value         string
	qualityWeight float64
	order         int
}

func negotiateMediaType(acceptHeader string, offeredTypes ...string) string {
	if len(offeredTypes) == 0 {
		return ""
	}
	if strings.TrimSpace(acceptHeader) == "" {
		return offeredTypes[0]
	}

	mediaRanges := parseAcceptHeader(acceptHeader)
	for _, mediaCandidate := range mediaRanges {
		for _, offeredType := range offeredTypes {
			if mediaMatchesType(mediaCandidate.value, offeredType) {
				return offeredType
			}
		}
	}
	return ""
}

func parseAcceptHeader(acceptHeader string) []mediaRange {
	headerParts := strings.Split(acceptHeader, ",")
	mediaRanges := make([]mediaRange, 0, len(headerParts))

	for index, rawMediaRange := range headerParts {
		rawMediaRange = strings.TrimSpace(rawMediaRange)
		if rawMediaRange == "" {
			continue
		}

		mediaTypeValue, mediaParameters, parseError := mime.ParseMediaType(rawMediaRange)
		if parseError != nil {
			continue
		}

		qualityWeight := 1.0
		if rawQualityWeight, hasQualityWeight := mediaParameters["q"]; hasQualityWeight {
			parsedQuality, parseError := strconv.ParseFloat(rawQualityWeight, 64)
			if parseError != nil || parsedQuality < 0 || parsedQuality > 1 {
				continue
			}
			qualityWeight = parsedQuality
		}
		if qualityWeight == 0 {
			continue
		}

		mediaRanges = append(mediaRanges, mediaRange{value: mediaTypeValue, qualityWeight: qualityWeight, order: index})
	}

	sort.SliceStable(mediaRanges, func(firstIndex, secondIndex int) bool {
		if mediaRanges[firstIndex].qualityWeight == mediaRanges[secondIndex].qualityWeight {
			return mediaSpecificity(mediaRanges[firstIndex].value) > mediaSpecificity(mediaRanges[secondIndex].value)
		}
		return mediaRanges[firstIndex].qualityWeight > mediaRanges[secondIndex].qualityWeight
	})

	return mediaRanges
}

func mediaSpecificity(mediaType string) int {
	switch {
	case mediaType == "*/*":
		return 0
	case strings.HasSuffix(mediaType, "/*"):
		return 1
	default:
		return 2
	}
}

func mediaMatchesType(acceptedType, offeredType string) bool {
	acceptedType = strings.ToLower(strings.TrimSpace(acceptedType))
	offeredType = strings.ToLower(strings.TrimSpace(offeredType))

	if acceptedType == "*/*" || acceptedType == offeredType {
		return true
	}

	slashIndex := strings.IndexByte(acceptedType, '/')
	if slashIndex < 0 {
		return false
	}

	return strings.HasSuffix(acceptedType, "/*") &&
		strings.HasPrefix(offeredType, acceptedType[:slashIndex+1])
}
