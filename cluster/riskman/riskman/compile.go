// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package riskman

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/pkg/errors"
)

const maxEvidence = 20

type fieldCol struct {
	col   string
	name  string
	label string
}

var fieldCols = map[riskv1.Event_Field]fieldCol{
	riskv1.Event_USER:      {col: "user_uid", name: "user_name", label: "user"},
	riskv1.Event_SESSION:   {col: "session_uid", name: "session_name", label: "session"},
	riskv1.Event_DEVICE:    {col: "device_uid", name: "device_name", label: "device"},
	riskv1.Event_SERVICE:   {col: "service_uid", name: "service_name", label: "service"},
	riskv1.Event_NAMESPACE: {col: "namespace_uid", name: "namespace_name", label: "namespace"},
	riskv1.Event_SOURCE_IP: {col: "source_ip", label: "sourceIP"},
	riskv1.Event_COUNTRY:   {col: "country", label: "country"},
	riskv1.Event_ASN:       {col: "asn", label: "asn"},
	riskv1.Event_ACTION:    {col: "action", label: "action"},
	riskv1.Event_TARGET:    {col: "target", label: "target"},
	riskv1.Event_REASON:    {col: "reason", label: "reason"},
}

func (f fieldCol) nameCol() string {
	if f.name != "" {
		return f.name
	}

	return f.col
}

var refCols = []string{
	"user_uid", "user_name", "session_uid", "session_name",
	"device_uid", "device_name", "service_uid", "service_name", "source_ip",
}

type matchRefs struct {
	userUID     string
	userName    string
	sessionUID  string
	sessionName string
	deviceUID   string
	deviceName  string
	serviceUID  string
	serviceName string
	sourceIP    string
}

func (r *matchRefs) dests() []any {
	return []any{
		&r.userUID, &r.userName, &r.sessionUID, &r.sessionName,
		&r.deviceUID, &r.deviceName, &r.serviceUID, &r.serviceName, &r.sourceIP,
	}
}

func (r *matchRefs) values() []any {
	return []any{
		nullStr(r.userUID), nullStr(r.userName), nullStr(r.sessionUID), nullStr(r.sessionName),
		nullStr(r.deviceUID), nullStr(r.deviceName), nullStr(r.serviceUID), nullStr(r.serviceName),
		nullStr(r.sourceIP),
	}
}

type match struct {
	occurrence string
	groupKey   string
	triggerAt  time.Time
	firstAt    time.Time
	lastAt     time.Time
	refs       matchRefs
	measures   []*riskv1.Signal_Spec_Measure
	labels     []*riskv1.Signal_Spec_Label
	evidence   []string
	isPartial  bool
	signalUID  string
}

type compiled struct {
	query string
	args  []any
	scan  func(rows *sql.Rows) (*match, error)
}

type builder struct {
	args []any
}

func (b *builder) p(arg any) string {
	b.args = append(b.args, arg)
	return fmt.Sprintf("$%d", len(b.args))
}

func (b *builder) in(col string, vals []any) string {
	items := make([]string, 0, len(vals))
	for _, val := range vals {
		items = append(items, b.p(val))
	}

	return fmt.Sprintf("%s IN (%s)", col, strings.Join(items, ", "))
}

func (b *builder) globs(col string, patterns []string) string {
	items := make([]string, 0, len(patterns))
	for _, pattern := range patterns {
		items = append(items, fmt.Sprintf("%s GLOB %s", col, b.p(pattern)))
	}

	return "(" + strings.Join(items, " OR ") + ")"
}

func enumArgs[T ~int32](vals []T) []any {
	ret := make([]any, 0, len(vals))
	for _, val := range vals {
		ret = append(ret, int32(val))
	}

	return ret
}

func strArgs(vals []string) []any {
	ret := make([]any, 0, len(vals))
	for _, val := range vals {
		ret = append(ret, val)
	}

	return ret
}

func (b *builder) filter(f *riskv1.EventFilter) (string, error) {
	if f == nil {
		return "true", nil
	}

	var conds []string

	if len(f.Kinds) > 0 {
		conds = append(conds, b.in("kind", enumArgs(f.Kinds)))
	}
	if len(f.Outcomes) > 0 {
		conds = append(conds, b.in("outcome", enumArgs(f.Outcomes)))
	}
	if len(f.Modes) > 0 {
		conds = append(conds, b.in("mode", enumArgs(f.Modes)))
	}
	if len(f.Actions) > 0 {
		conds = append(conds, b.globs("action", f.Actions))
	}
	if len(f.Targets) > 0 {
		conds = append(conds, b.globs("target", f.Targets))
	}
	if len(f.Reasons) > 0 {
		conds = append(conds, b.in("reason", strArgs(f.Reasons)))
	}
	if len(f.Flags) > 0 {
		conds = append(conds, fmt.Sprintf("(flags & %s) <> 0", b.p(getFlagsMask(f.Flags))))
	}
	if len(f.Users) > 0 {
		conds = append(conds, b.in("user_name", strArgs(f.Users)))
	}
	if len(f.Groups) > 0 {
		items := make([]string, 0, len(f.Groups))
		for _, group := range f.Groups {
			items = append(items, b.p(group))
		}
		conds = append(conds, fmt.Sprintf(
			"user_uid IN (SELECT uid FROM dim_user WHERE list_has_any(groups, [%s]))", strings.Join(items, ", ")))
	}
	if len(f.UserTypes) > 0 {
		conds = append(conds, fmt.Sprintf(
			"user_uid IN (SELECT uid FROM dim_user WHERE %s)", b.in("type", enumArgs(f.UserTypes))))
	}
	if len(f.Services) > 0 {
		conds = append(conds, b.in("service_name", strArgs(f.Services)))
	}
	if len(f.Namespaces) > 0 {
		conds = append(conds, b.in("namespace_name", strArgs(f.Namespaces)))
	}
	if len(f.Countries) > 0 {
		conds = append(conds, b.in("country", strArgs(f.Countries)))
	}
	if len(f.SourceNetworks) > 0 {
		items := make([]string, 0, len(f.SourceNetworks))
		for _, network := range f.SourceNetworks {
			prefix, err := riskutils.ParseNetwork(network)
			if err != nil {
				return "", err
			}
			lo, hi := getNetworkKeyRange(prefix)
			items = append(items, fmt.Sprintf("(ip_key >= %s AND ip_key <= %s)", b.p(lo), b.p(hi)))
		}
		conds = append(conds, "("+strings.Join(items, " OR ")+")")
	}

	if len(conds) == 0 {
		return "true", nil
	}

	return "(" + strings.Join(conds, " AND ") + ")", nil
}

func (b *builder) where(spec *riskv1.Detection_Spec, from, to time.Time, step *riskv1.EventFilter, notNull []string) (string, error) {
	conds := []string{
		fmt.Sprintf("ts >= %s", b.p(from)),
		fmt.Sprintf("ts < %s", b.p(to)),
	}

	filter, err := b.filter(spec.Filter)
	if err != nil {
		return "", err
	}
	conds = append(conds, filter)

	if step != nil {
		filter, err := b.filter(step)
		if err != nil {
			return "", err
		}
		conds = append(conds, filter)
	}

	for _, exception := range spec.Exceptions {
		filter, err := b.filter(exception)
		if err != nil {
			return "", err
		}
		conds = append(conds, fmt.Sprintf("NOT COALESCE(%s, false)", filter))
	}

	for _, col := range notNull {
		conds = append(conds, fmt.Sprintf("%s IS NOT NULL", col))
	}

	return strings.Join(conds, " AND "), nil
}

func getFieldCols(fields []riskv1.Event_Field) []string {
	ret := make([]string, 0, len(fields))
	for _, field := range fields {
		ret = append(ret, fieldCols[field].col)
	}

	return ret
}

type groupValue struct {
	field riskv1.Event_Field
	value sql.NullString
	name  sql.NullString
}

func newGroupValues(fields []riskv1.Event_Field) []*groupValue {
	ret := make([]*groupValue, 0, len(fields))
	for _, field := range fields {
		ret = append(ret, &groupValue{field: field})
	}

	return ret
}

func groupDests(vals []*groupValue) []any {
	ret := make([]any, 0, 2*len(vals))
	for _, val := range vals {
		ret = append(ret, &val.value, &val.name)
	}

	return ret
}

func getGroupKey(vals []*groupValue) string {
	items := make([]string, 0, len(vals))
	for _, val := range vals {
		items = append(items, val.value.String)
	}

	ret, _ := json.Marshal(items)
	return string(ret)
}

func getGroupLabels(vals []*groupValue) []*riskv1.Signal_Spec_Label {
	var ret []*riskv1.Signal_Spec_Label
	for _, val := range vals {
		value := val.name.String
		if value == "" {
			value = val.value.String
		}

		ret = append(ret, &riskv1.Signal_Spec_Label{
			Name:  fieldCols[val.field].label,
			Value: value,
		})
	}

	return ret
}

func setGroupRefs(refs *matchRefs, vals []*groupValue) {
	for _, val := range vals {
		switch val.field {
		case riskv1.Event_USER:
			refs.userUID, refs.userName = val.value.String, val.name.String
		case riskv1.Event_SESSION:
			refs.sessionUID, refs.sessionName = val.value.String, val.name.String
		case riskv1.Event_DEVICE:
			refs.deviceUID, refs.deviceName = val.value.String, val.name.String
		case riskv1.Event_SERVICE:
			refs.serviceUID, refs.serviceName = val.value.String, val.name.String
		case riskv1.Event_SOURCE_IP:
			refs.sourceIP = val.value.String
		}
	}
}

func groupSelect(prefix string, fields []riskv1.Event_Field, aggregate bool) []string {
	var ret []string
	for i, field := range fields {
		fc := fieldCols[field]
		name := fmt.Sprintf("CAST(%s AS VARCHAR)", fc.nameCol())
		if aggregate {
			name = fmt.Sprintf("CAST(arg_max(%s, (ts, id)) AS VARCHAR)", fc.nameCol())
		}
		ret = append(ret,
			fmt.Sprintf("CAST(%s AS VARCHAR) AS %s%d", fc.col, prefix, i),
			fmt.Sprintf("%s AS %sn%d", name, prefix, i))
	}

	return ret
}

func joinCond(left, right, prefix string, n int) string {
	if n == 0 {
		return "true"
	}

	conds := make([]string, 0, n)
	for i := range n {
		conds = append(conds, fmt.Sprintf("%s.%s%d = %s.%s%d", left, prefix, i, right, prefix, i))
	}

	return strings.Join(conds, " AND ")
}

func toStrings(arg any) []string {
	items, _ := arg.([]any)

	ret := make([]string, 0, len(items))
	for _, item := range items {
		if str, ok := item.(string); ok {
			ret = append(ret, str)
		}
	}

	return ret
}

func alignDown(t time.Time, interval time.Duration) time.Time {
	us := interval.Microseconds()
	if us <= 0 {
		return t.UTC()
	}

	return time.UnixMicro(t.UnixMicro() / us * us).UTC()
}

func alignUp(t time.Time, interval time.Duration) time.Time {
	ret := alignDown(t, interval)
	if ret.Before(t) {
		ret = ret.Add(interval)
	}

	return ret
}

func compile(spec *riskv1.Detection_Spec, lo, hi time.Time) (*compiled, error) {
	switch spec.Type.(type) {
	case *riskv1.Detection_Spec_Threshold_:
		return compileThreshold(spec, lo, hi)
	case *riskv1.Detection_Spec_NewValue_:
		return compileNewValue(spec, lo, hi)
	case *riskv1.Detection_Spec_Sequence_:
		return compileSequence(spec, lo, hi)
	case *riskv1.Detection_Spec_ImpossibleTravel_:
		return compileImpossibleTravel(spec, lo, hi)
	default:
		return nil, errors.Errorf("Unsupported Detection type")
	}
}

func compileThreshold(spec *riskv1.Detection_Spec, lo, hi time.Time) (*compiled, error) {
	threshold := spec.GetThreshold()
	interval := riskutils.GetInterval(spec)
	b := &builder{}

	where, err := b.where(spec, lo, hi, nil, getFieldCols(threshold.GroupBy))
	if err != nil {
		return nil, err
	}

	bucket := fmt.Sprintf("epoch_us(ts) // %d", interval.Microseconds())

	from := "event WHERE " + where
	evidenceKey := "(ts, id)"
	for _, cond := range threshold.Conditions {
		if cond.Aggregation != riskv1.Detection_Spec_Threshold_Condition_DISTINCT_COUNT {
			continue
		}

		partition := append([]string{bucket}, getFieldCols(threshold.GroupBy)...)
		partition = append(partition, fieldCols[cond.Field].col)
		from = fmt.Sprintf("(SELECT *, row_number() OVER (PARTITION BY %s ORDER BY ts, id) AS rn FROM event WHERE %s)",
			strings.Join(partition, ", "), where)
		evidenceKey = fmt.Sprintf("(%s IS NULL, rn, ts, id)", fieldCols[cond.Field].col)
		break
	}

	sel := []string{bucket + " AS bucket"}
	sel = append(sel, groupSelect("g", threshold.GroupBy, true)...)

	groupBy := []string{"bucket"}
	for i := range threshold.GroupBy {
		groupBy = append(groupBy, fmt.Sprintf("g%d", i))
	}

	var having []string
	var measureNames []string
	for i, cond := range threshold.Conditions {
		expr := "COUNT(*)"
		name := "count"
		if cond.Aggregation == riskv1.Detection_Spec_Threshold_Condition_DISTINCT_COUNT {
			fc := fieldCols[cond.Field]
			expr = fmt.Sprintf("COUNT(DISTINCT %s)", fc.col)
			name = fmt.Sprintf("distinct_%s", fc.label)
		}
		sel = append(sel, fmt.Sprintf("%s AS c%d", expr, i))
		having = append(having, fmt.Sprintf("%s >= %d", expr, cond.Min))
		measureNames = append(measureNames, name)
	}

	sel = append(sel, "MIN(ts) AS first_at", "MAX(ts) AS last_at",
		fmt.Sprintf("arg_min(id, %s, %d) AS evidence", evidenceKey, maxEvidence))

	hasOwner := slices.Contains(threshold.GroupBy, riskv1.Event_SESSION) &&
		!slices.Contains(threshold.GroupBy, riskv1.Event_USER)
	if hasOwner {
		sel = append(sel, "arg_min_null(user_uid, (ts, id)) AS owner_uid", "arg_min_null(user_name, (ts, id)) AS owner_name")
	}

	query := fmt.Sprintf("SELECT %s FROM %s GROUP BY %s HAVING %s ORDER BY %s",
		strings.Join(sel, ", "), from, strings.Join(groupBy, ", "), strings.Join(having, " AND "),
		strings.Join(groupBy, ", "))

	return &compiled{
		query: query,
		args:  b.args,
		scan: func(rows *sql.Rows) (*match, error) {
			var bucket int64
			vals := newGroupValues(threshold.GroupBy)
			counts := make([]int64, len(threshold.Conditions))
			ret := &match{}
			var evidence any

			dests := []any{&bucket}
			dests = append(dests, groupDests(vals)...)
			for i := range counts {
				dests = append(dests, &counts[i])
			}
			dests = append(dests, &ret.firstAt, &ret.lastAt, &evidence)

			var ownerUID, ownerName sql.NullString
			if hasOwner {
				dests = append(dests, &ownerUID, &ownerName)
			}

			if err := rows.Scan(dests...); err != nil {
				return nil, err
			}

			ret.refs.userUID, ret.refs.userName = ownerUID.String, ownerName.String
			ret.triggerAt = time.UnixMicro(bucket * interval.Microseconds()).UTC()
			ret.groupKey = getGroupKey(vals)
			ret.occurrence = fmt.Sprintf("%d:%s", bucket, ret.groupKey)
			ret.labels = getGroupLabels(vals)
			ret.evidence = toStrings(evidence)
			setGroupRefs(&ret.refs, vals)

			for i, count := range counts {
				ret.measures = append(ret.measures, &riskv1.Signal_Spec_Measure{
					Name:  measureNames[i],
					Value: float64(count),
				})
			}

			return ret, nil
		},
	}, nil
}

func refSelect(table string, aggregate bool) []string {
	ret := make([]string, 0, len(refCols))
	for _, col := range refCols {
		switch {
		case aggregate:
			ret = append(ret, fmt.Sprintf("arg_min_null(%s, (ts, id)) AS %s", col, col))
		case table != "":
			ret = append(ret, fmt.Sprintf("%s.%s", table, col))
		default:
			ret = append(ret, col)
		}
	}

	return ret
}

func scanRefs(refs *matchRefs) ([]any, func()) {
	vals := make([]sql.NullString, len(refCols))
	dests := make([]any, 0, len(vals))
	for i := range vals {
		dests = append(dests, &vals[i])
	}

	return dests, func() {
		for i, dest := range refs.dests() {
			*(dest.(*string)) = vals[i].String
		}
	}
}

func compileNewValue(spec *riskv1.Detection_Spec, lo, hi time.Time) (*compiled, error) {
	nv := spec.GetNewValue()
	interval := riskutils.GetInterval(spec)
	learningPeriod := riskutils.GetLearningPeriod(nv)
	b := &builder{}

	notNull := append(getFieldCols(nv.GroupBy), getFieldCols(nv.Fields)...)

	curWhere, err := b.where(spec, lo, hi, nil, notNull)
	if err != nil {
		return nil, err
	}

	histWhere, err := b.where(spec, lo.Add(-learningPeriod), hi, nil, notNull)
	if err != nil {
		return nil, err
	}

	var daysSel, histSel []string
	for i, field := range nv.GroupBy {
		daysSel = append(daysSel, fmt.Sprintf("g%d", i))
		histSel = append(histSel, fmt.Sprintf("CAST(%s AS VARCHAR) AS g%d", fieldCols[field].col, i))
	}
	for i, field := range nv.Fields {
		histSel = append(histSel, fmt.Sprintf("CAST(%s AS VARCHAR) AS v%d", fieldCols[field].col, i))
	}
	daysSel = append(daysSel, "d")

	curSel := []string{fmt.Sprintf("epoch_us(ts) // %d AS bucket", interval.Microseconds())}
	curSel = append(curSel, groupSelect("g", nv.GroupBy, true)...)
	curSel = append(curSel, groupSelect("v", nv.Fields, true)...)
	curSel = append(curSel,
		"arg_min(id, (ts, id)) AS id", "MIN(ts) AS first_at", "MAX(ts) AS last_at", "COUNT(*) AS cnt")
	curSel = append(curSel, refSelect("", true)...)

	outSel := []string{"cur.bucket"}
	for i := range nv.GroupBy {
		outSel = append(outSel, fmt.Sprintf("cur.g%d", i), fmt.Sprintf("cur.gn%d", i))
	}
	for i := range nv.Fields {
		outSel = append(outSel, fmt.Sprintf("cur.v%d", i), fmt.Sprintf("cur.vn%d", i))
	}
	outSel = append(outSel, "cur.id", "cur.first_at", "cur.last_at", "cur.cnt")
	outSel = append(outSel, refSelect("cur", false)...)

	bucketStart := fmt.Sprintf("make_timestamp(cur.bucket * %d)", interval.Microseconds())
	inHistory := func(table string) string {
		return fmt.Sprintf("%s.mx >= %s - %s AND %s.mn < %s",
			table, bucketStart, intervalLiteral(learningPeriod), table, bucketStart)
	}

	query := fmt.Sprintf(`WITH cur AS (SELECT %s FROM event WHERE %s GROUP BY ALL),
seen AS (SELECT %s, CAST(ts AS DATE) AS d, MIN(ts) AS mn, MAX(ts) AS mx FROM event WHERE %s GROUP BY ALL),
days AS (SELECT %s, MIN(mn) AS mn, MAX(mx) AS mx FROM seen GROUP BY ALL)
SELECT %s FROM cur
WHERE (SELECT COUNT(*) FROM days WHERE %s AND %s) >= %d
AND NOT EXISTS (SELECT 1 FROM seen WHERE %s AND %s AND %s)
ORDER BY cur.first_at, cur.id`,
		strings.Join(curSel, ", "), curWhere,
		strings.Join(histSel, ", "), histWhere,
		strings.Join(daysSel, ", "),
		strings.Join(outSel, ", "),
		joinCond("days", "cur", "g", len(nv.GroupBy)), inHistory("days"), riskutils.GetMinActiveDays(nv),
		joinCond("seen", "cur", "g", len(nv.GroupBy)), joinCond("seen", "cur", "v", len(nv.Fields)), inHistory("seen"))

	return &compiled{
		query: query,
		args:  b.args,
		scan: func(rows *sql.Rows) (*match, error) {
			groups := newGroupValues(nv.GroupBy)
			values := newGroupValues(nv.Fields)
			ret := &match{}
			var bucket int64
			var id string
			var count int64

			refDests, setRefs := scanRefs(&ret.refs)

			dests := []any{&bucket}
			dests = append(dests, groupDests(groups)...)
			dests = append(dests, groupDests(values)...)
			dests = append(dests, &id, &ret.firstAt, &ret.lastAt, &count)
			dests = append(dests, refDests...)

			if err := rows.Scan(dests...); err != nil {
				return nil, err
			}

			setRefs()
			setGroupRefs(&ret.refs, groups)

			ret.triggerAt = ret.firstAt
			ret.groupKey = getGroupKey(groups)
			ret.occurrence = fmt.Sprintf("%d:%s:%s", bucket, ret.groupKey, getGroupKey(values))
			ret.labels = append(getGroupLabels(groups), getGroupLabels(values)...)
			ret.evidence = []string{id}
			ret.measures = []*riskv1.Signal_Spec_Measure{
				{
					Name:  "count",
					Value: float64(count),
				},
			}

			return ret, nil
		},
	}, nil
}

func intervalLiteral(d time.Duration) string {
	return fmt.Sprintf("INTERVAL '%d microseconds'", d.Microseconds())
}

func compileSequence(spec *riskv1.Detection_Spec, lo, hi time.Time) (*compiled, error) {
	seq := spec.GetSequence()
	maxSpan := riskutils.GetMaxSpan(seq)
	b := &builder{}

	groupCols := getFieldCols(seq.GroupBy)

	aWhere, err := b.where(spec, lo.Add(-maxSpan), hi, seq.Steps[0].Filter, groupCols)
	if err != nil {
		return nil, err
	}

	bWhere, err := b.where(spec, lo.Add(-maxSpan), hi, seq.Steps[1].Filter, groupCols)
	if err != nil {
		return nil, err
	}

	var aSel, partition []string
	for i, col := range groupCols {
		aSel = append(aSel, fmt.Sprintf("CAST(%s AS VARCHAR) AS g%d", col, i))
		partition = append(partition, fmt.Sprintf("CAST(%s AS VARCHAR)", col))
	}

	bSel := append(groupSelect("g", seq.GroupBy, false), refSelect("", false)...)
	bSel = append(bSel, fmt.Sprintf("lag(ts) OVER (PARTITION BY %s ORDER BY ts, id) AS prev_ts",
		strings.Join(partition, ", ")))

	var outSel []string
	for i := range seq.GroupBy {
		outSel = append(outSel, fmt.Sprintf("b.g%d", i), fmt.Sprintf("b.gn%d", i))
	}
	outSel = append(outSel, refSelect("b", false)...)

	query := fmt.Sprintf(`WITH a AS (SELECT id, ts, %s FROM event WHERE %s),
b AS (SELECT id, ts, %s FROM event WHERE %s)
SELECT b.id, b.ts, %s, COUNT(*) AS ca, MIN(a.ts) AS first_at, arg_min(a.id, (a.ts, a.id), %d) AS evidence
FROM b JOIN a ON %s AND a.ts >= b.ts - %s AND a.ts < b.ts AND (b.prev_ts IS NULL OR a.ts > b.prev_ts)
WHERE b.ts >= %s
GROUP BY ALL
HAVING COUNT(*) >= %d
ORDER BY b.ts, b.id`,
		strings.Join(aSel, ", "), aWhere,
		strings.Join(bSel, ", "), bWhere,
		strings.Join(outSel, ", "), maxEvidence-1,
		joinCond("a", "b", "g", len(groupCols)), intervalLiteral(maxSpan),
		b.p(lo), riskutils.GetStepMinCount(seq.Steps[0]))

	return &compiled{
		query: query,
		args:  b.args,
		scan: func(rows *sql.Rows) (*match, error) {
			groups := newGroupValues(seq.GroupBy)
			ret := &match{}
			var id string
			var countA int64
			var evidence any

			refDests, setRefs := scanRefs(&ret.refs)

			dests := []any{&id, &ret.triggerAt}
			dests = append(dests, groupDests(groups)...)
			dests = append(dests, refDests...)
			dests = append(dests, &countA, &ret.firstAt, &evidence)

			if err := rows.Scan(dests...); err != nil {
				return nil, err
			}

			setRefs()
			setGroupRefs(&ret.refs, groups)

			ret.lastAt = ret.triggerAt
			ret.groupKey = getGroupKey(groups)
			ret.occurrence = id
			ret.labels = getGroupLabels(groups)
			ret.evidence = append([]string{id}, toStrings(evidence)...)
			ret.measures = []*riskv1.Signal_Spec_Measure{
				{
					Name:  "first_step_count",
					Value: float64(countA),
				},
			}

			return ret, nil
		},
	}, nil
}

func compileImpossibleTravel(spec *riskv1.Detection_Spec, lo, hi time.Time) (*compiled, error) {
	travel := spec.GetImpossibleTravel()
	lookback := riskutils.GetTravelLookback(travel)
	b := &builder{}

	where, err := b.where(spec, lo.Add(-lookback), hi, &riskv1.EventFilter{
		Kinds:    []riskv1.Event_Kind{riskv1.Event_AUTHENTICATION},
		Outcomes: []riskv1.Event_Outcome{riskv1.Event_SUCCESS},
	}, []string{"user_uid", "lat", "lon"})
	if err != nil {
		return nil, err
	}

	const distance = `12742 * asin(sqrt(least(1, greatest(0, pow(sin(radians(lat - p_lat) / 2), 2) +
	cos(radians(p_lat)) * cos(radians(lat)) * pow(sin(radians(lon - p_lon) / 2), 2)))))`

	query := fmt.Sprintf(`WITH e AS (
	SELECT id, ts, %s, country, lat, lon, COALESCE(radius, 0) AS radius FROM event WHERE %s
), p AS (
	SELECT *, lag(id) OVER w AS p_id, lag(ts) OVER w AS p_ts, lag(lat) OVER w AS p_lat,
		lag(lon) OVER w AS p_lon, lag(radius) OVER w AS p_radius,
		lag(country) OVER w AS p_country, lag(source_ip) OVER w AS p_ip
	FROM e WINDOW w AS (PARTITION BY user_uid ORDER BY ts, id)
), d AS (
	SELECT *, greatest(%s - radius - p_radius, 0) AS dist,
		(epoch_us(ts) - epoch_us(p_ts)) / 1000000.0 AS secs
	FROM p WHERE p_id IS NOT NULL AND ts >= %s AND ts - p_ts <= %s
)
SELECT id, p_id, ts, p_ts, %s, COALESCE(country, ''), COALESCE(p_country, ''), COALESCE(p_ip, ''), dist, secs
FROM d WHERE dist >= %d AND dist * 3600 > %d * secs
ORDER BY ts, id`,
		strings.Join(refSelect("", false), ", "), where,
		distance, b.p(lo), intervalLiteral(lookback),
		strings.Join(refSelect("", false), ", "),
		riskutils.GetMinDistanceKm(travel), riskutils.GetMaxSpeedKmh(travel))

	return &compiled{
		query: query,
		args:  b.args,
		scan: func(rows *sql.Rows) (*match, error) {
			ret := &match{}
			var id, prevID, country, prevCountry, prevIP string
			var dist, secs float64

			refDests, setRefs := scanRefs(&ret.refs)

			dests := []any{&id, &prevID, &ret.triggerAt, &ret.firstAt}
			dests = append(dests, refDests...)
			dests = append(dests, &country, &prevCountry, &prevIP, &dist, &secs)

			if err := rows.Scan(dests...); err != nil {
				return nil, err
			}

			setRefs()

			ret.lastAt = ret.triggerAt
			groupKey, _ := json.Marshal([]string{ret.refs.userUID})
			ret.groupKey = string(groupKey)
			ret.occurrence = id
			ret.evidence = []string{id, prevID}
			ret.labels = []*riskv1.Signal_Spec_Label{
				{Name: "user", Value: ret.refs.userName},
				{Name: "fromCountry", Value: prevCountry},
				{Name: "toCountry", Value: country},
				{Name: "fromSourceIP", Value: prevIP},
				{Name: "toSourceIP", Value: ret.refs.sourceIP},
			}
			ret.measures = []*riskv1.Signal_Spec_Measure{
				{Name: "distance_km", Value: dist},
				{Name: "elapsed_seconds", Value: secs},
			}
			if secs > 0 {
				ret.measures = append(ret.measures, &riskv1.Signal_Spec_Measure{
					Name:  "speed_kmh",
					Value: dist * 3600 / secs,
				})
			}

			return ret, nil
		},
	}, nil
}
