package guardrails

import (
	"fmt"
	"slices"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/managed"
)

func applyMask(current, in Limits, mask []string) (Limits, FieldErrors) {
	if len(mask) == 0 {
		mask = Fields
	}
	out := current
	for _, f := range mask {
		switch f {
		case FieldMaxConcurrent:
			out.MaxConcurrent = in.MaxConcurrent
		case FieldMaxConcurrentPerUser:
			out.MaxConcurrentPerUser = in.MaxConcurrentPerUser
		case FieldRate:
			out.Rate = in.Rate
		case FieldRatePerUser:
			out.RatePerUser = in.RatePerUser
		case FieldTimeout:
			out.Timeout = in.Timeout
		case FieldMaxTimeRange:
			out.MaxTimeRange = in.MaxTimeRange
		case FieldMCPLogsMaxRows:
			out.MCPLogsMaxRows = in.MCPLogsMaxRows
		case FieldMCPLogsMaxBytes:
			out.MCPLogsMaxBytes = in.MCPLogsMaxBytes
		case FieldMaxStreams:
			out.MaxStreams = in.MaxStreams
		case FieldMaxStreamsPerUser:
			out.MaxStreamsPerUser = in.MaxStreamsPerUser
		case FieldMaxStreamBytesPerMin:
			out.MaxStreamBytesPerMin = in.MaxStreamBytesPerMin
		case FieldMaxStreamTargets:
			out.MaxStreamTargets = in.MaxStreamTargets
		case managed.Field:
		default:
			return Limits{}, FieldErrors{"update_mask": fmt.Sprintf("Unknown field %q; expected one of %v.", f, Fields)}
		}
	}
	return out, nil
}

func validate(l Limits, mask []string, cfg MCPLogConfig) FieldErrors {
	errs := FieldErrors{}
	checked := func(f string) bool { return len(mask) == 0 || slices.Contains(mask, f) }

	checkCount := func(field string, v *int) {
		if v != nil && (*v < 1 || *v > MaxConcurrentCeiling) {
			errs[field] = fmt.Sprintf("Ensure this value is between 1 and %d.", MaxConcurrentCeiling)
		}
	}
	checkRate := func(field string, r *Rate) { checkRate(errs, field, r) }

	if checked(FieldMaxConcurrent) {
		checkCount(FieldMaxConcurrent, l.MaxConcurrent)
	}
	if checked(FieldMaxConcurrentPerUser) {
		checkCount(FieldMaxConcurrentPerUser, l.MaxConcurrentPerUser)
	}
	if checked(FieldRate) {
		checkRate(FieldRate, l.Rate)
	}
	if checked(FieldRatePerUser) {
		checkRate(FieldRatePerUser, l.RatePerUser)
	}
	if checked(FieldTimeout) {
		switch {
		case l.Timeout == 0:
			errs[FieldTimeout] = "This field is required."
		case l.Timeout < MinTimeout || l.Timeout > MaxTimeout:
			errs[FieldTimeout] = fmt.Sprintf("Ensure this value is between %s and %s.", MinTimeout, MaxTimeout)
		case l.Timeout%time.Millisecond != 0:
			errs[FieldTimeout] = "Ensure this value is a whole number of milliseconds."
		}
	}
	if checked(FieldMaxTimeRange) && l.MaxTimeRange != nil {
		switch r := *l.MaxTimeRange; {
		case r < MinTimeRange || r > MaxTimeRange:
			errs[FieldMaxTimeRange] = fmt.Sprintf("Ensure this value is between %s and %s.", MinTimeRange, MaxTimeRange)
		case r%time.Millisecond != 0:
			errs[FieldMaxTimeRange] = "Ensure this value is a whole number of milliseconds."
		}
	}
	if checked(FieldMCPLogsMaxRows) && l.MCPLogsMaxRows != nil {
		if v := *l.MCPLogsMaxRows; v < 1 || v > cfg.MaxRows {
			errs[FieldMCPLogsMaxRows] = fmt.Sprintf("Ensure this value is between 1 and %d.", cfg.MaxRows)
		}
	}
	if checked(FieldMCPLogsMaxBytes) && l.MCPLogsMaxBytes != nil {
		if v := *l.MCPLogsMaxBytes; v < MinMCPLogsBytes || v > cfg.MaxBytes {
			errs[FieldMCPLogsMaxBytes] = fmt.Sprintf("Ensure this value is between %d and %d.", MinMCPLogsBytes, cfg.MaxBytes)
		}
	}
	if checked(FieldMaxStreams) {
		checkCount(FieldMaxStreams, l.MaxStreams)
	}
	if checked(FieldMaxStreamsPerUser) {
		checkCount(FieldMaxStreamsPerUser, l.MaxStreamsPerUser)
	}
	if checked(FieldMaxStreamBytesPerMin) && l.MaxStreamBytesPerMin != nil {
		if v := *l.MaxStreamBytesPerMin; v < MinStreamBytesPerMin || v > MaxStreamBytesPerMin {
			errs[FieldMaxStreamBytesPerMin] = fmt.Sprintf("Ensure this value is between %d and %d.", MinStreamBytesPerMin, MaxStreamBytesPerMin)
		}
	}
	if checked(FieldMaxStreamTargets) {
		checkCount(FieldMaxStreamTargets, l.MaxStreamTargets)
	}
	if len(errs) == 0 {
		return nil
	}
	return errs
}

func checkRate(errs FieldErrors, field string, r *Rate) {
	if r == nil {
		return
	}
	if r.Requests < 1 || r.Requests > MaxRateRequests {
		errs[field+".requests"] = fmt.Sprintf("Ensure this value is between 1 and %d.", MaxRateRequests)
	}
	if r.Period < MinRatePeriod || r.Period > MaxRatePeriod {
		errs[field+".period"] = fmt.Sprintf("Ensure this value is between %s and %s.", MinRatePeriod, MaxRatePeriod)
	} else if r.Period%time.Millisecond != 0 {
		errs[field+".period"] = "Ensure this value is a whole number of milliseconds."
	}
}
