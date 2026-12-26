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
	"math"
	"slices"
	"strings"
	"time"

	"github.com/octelium/octelium-ee/cluster/common/riskutils"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/pkg/apiutils/ucorev1"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/pkg/errors"
	"google.golang.org/protobuf/proto"
)

type fieldCol struct {
	col  string
	name string
}

var fieldCols = map[riskv1.Event_Field]fieldCol{
	riskv1.Event_USER:      {col: "user_uid", name: "user_name"},
	riskv1.Event_SESSION:   {col: "session_uid", name: "session_name"},
	riskv1.Event_DEVICE:    {col: "device_uid", name: "device_name"},
	riskv1.Event_SERVICE:   {col: "service_uid", name: "service_name"},
	riskv1.Event_NAMESPACE: {col: "namespace_uid", name: "namespace_name"},
	riskv1.Event_SOURCE_IP: {col: "source_ip"},
	riskv1.Event_COUNTRY:   {col: "country"},
	riskv1.Event_ASN:       {col: "asn"},
	riskv1.Event_REASON:    {col: "reason"},
}

var measureCols = map[riskv1.Event_Measure]string{
	riskv1.Event_SENT_BYTES:     "sent_bytes",
	riskv1.Event_RECEIVED_BYTES: "received_bytes",
	riskv1.Event_TOKENS:         "tokens",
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
	groupKey string
	at       time.Time
	firstAt  time.Time
	refs     matchRefs
	eventIDs []string
	status   *riskv1.Detection_Status
}

var fieldKinds = map[riskv1.Event_Field]string{
	riskv1.Event_USER:      ucorev1.KindUser,
	riskv1.Event_SESSION:   ucorev1.KindSession,
	riskv1.Event_DEVICE:    ucorev1.KindDevice,
	riskv1.Event_SERVICE:   ucorev1.KindService,
	riskv1.Event_NAMESPACE: ucorev1.KindNamespace,
}

func getGroupFields(spec *riskv1.DetectionRule_Spec) []riskv1.Event_Field {
	ret := slices.Clone(riskutils.GetGroupBy(spec))
	slices.Sort(ret)
	return slices.Compact(ret)
}

func (r *matchRefs) mask(fields []riskv1.Event_Field) {
	ret := matchRefs{}
	if slices.Contains(fields, riskv1.Event_USER) || slices.Contains(fields, riskv1.Event_SESSION) {
		ret.userUID, ret.userName = r.userUID, r.userName
	}
	if slices.Contains(fields, riskv1.Event_SESSION) {
		ret.sessionUID, ret.sessionName = r.sessionUID, r.sessionName
	}
	if slices.Contains(fields, riskv1.Event_DEVICE) {
		ret.deviceUID, ret.deviceName = r.deviceUID, r.deviceName
	}
	if slices.Contains(fields, riskv1.Event_SERVICE) {
		ret.serviceUID, ret.serviceName = r.serviceUID, r.serviceName
	}
	if slices.Contains(fields, riskv1.Event_SOURCE_IP) {
		ret.sourceIP = r.sourceIP
	}

	*r = ret
}

type compiled struct {
	query string
	args  []any
	scan  func(rows *sql.Rows) (*match, error)
}

type ruleQuery struct {
	*builder
	lo    string
	where string
}

func newRuleQuery(spec *riskv1.DetectionRule_Spec, mc *matchCtx, lo, hi time.Time, lookback time.Duration,
	notNull []riskv1.Event_Field, conds ...string) (*ruleQuery, error) {
	ret := &ruleQuery{
		builder: &builder{
			mc:   mc,
			tsLo: lo.Add(-lookback),
			tsHi: hi,
		},
	}

	ret.lo = ret.p(lo.UTC())
	items := []string{
		fmt.Sprintf("e.ts >= %s", ret.p(lo.Add(-lookback).UTC())),
		fmt.Sprintf("e.ts < %s", ret.p(hi.UTC())),
	}

	filter, err := ret.ruleFilter(spec)
	if err != nil {
		return nil, err
	}
	items = append(items, filter)
	items = append(items, getMeasureConds(spec)...)

	for _, field := range notNull {
		items = append(items, fmt.Sprintf("e.%s IS NOT NULL", fieldCols[field].col))
	}
	items = append(items, conds...)

	ret.where = strings.Join(items, " AND ")

	return ret, nil
}

func getMeasureConds(spec *riskv1.DetectionRule_Spec) []string {
	var conds []string
	for _, item := range spec.GetThreshold().GetSums() {
		conds = append(conds, fmt.Sprintf("e.%s IS NOT NULL", measureCols[item.Measure]))
	}
	if len(conds) == 0 {
		return nil
	}

	return []string{"(" + strings.Join(conds, " OR ") + ")"}
}

func (q *ruleQuery) setGroups(fields []riskv1.Event_Field, groups []string) {
	if len(fields) == 0 || len(groups) == 0 {
		return
	}

	vals := make([][]string, len(fields))
	for _, group := range groups {
		for i, val := range getGroupValues(group) {
			vals[i] = append(vals[i], val)
		}
	}

	var cols, lists []string
	for i, field := range fields {
		cols = append(cols, fmt.Sprintf("CAST(e.%s AS VARCHAR)", fieldCols[field].col))
		lists = append(lists, fmt.Sprintf("unnest(%s) AS g%d", q.p(vals[i]), i))
	}

	q.where += fmt.Sprintf(" AND (%s) IN (SELECT (%s) FROM (SELECT %s))", strings.Join(cols, ", "),
		strings.Join(fieldKeys("g", len(fields)), ", "), strings.Join(lists, ", "))
}

func getLookback(spec *riskv1.DetectionRule_Spec) time.Duration {
	switch spec.Type.(type) {
	case *riskv1.DetectionRule_Spec_NewValue_:
		return riskutils.GetLearningPeriod(spec.GetNewValue())
	case *riskv1.DetectionRule_Spec_ImpossibleTravel_:
		return riskutils.GetTravelLookback(spec.GetImpossibleTravel())
	default:
		return riskutils.GetWindow(spec)
	}
}

type fieldValue struct {
	field riskv1.Event_Field
	value sql.NullString
	name  sql.NullString
}

func newFieldValues(fields []riskv1.Event_Field) []*fieldValue {
	ret := make([]*fieldValue, 0, len(fields))
	for _, field := range fields {
		ret = append(ret, &fieldValue{field: field})
	}

	return ret
}

func getFieldDests(vals []*fieldValue) []any {
	ret := make([]any, 0, 2*len(vals))
	for _, val := range vals {
		ret = append(ret, &val.value, &val.name)
	}

	return ret
}

func getGroupKey(vals []*fieldValue) string {
	items := make([]string, 0, len(vals))
	for _, val := range vals {
		items = append(items, val.value.String)
	}

	return getGroupKeyFromValues(items)
}

func getGroupKeyFromValues(items []string) string {
	ret, _ := json.Marshal(items)
	return string(ret)
}

func getGroupValues(key string) []string {
	var ret []string
	json.Unmarshal([]byte(key), &ret)
	return ret
}

func toFieldValues(vals []*fieldValue) []*riskv1.Detection_Status_FieldValue {
	ret := make([]*riskv1.Detection_Status_FieldValue, 0, len(vals))
	for _, val := range vals {
		value := val.name.String
		if value == "" {
			value = val.value.String
		}

		item := &riskv1.Detection_Status_FieldValue{
			Field: val.field,
			Value: value,
		}
		if kind, ok := fieldKinds[val.field]; ok {
			item.Ref = getRef(kind, val.value.String, val.name.String)
		}

		ret = append(ret, item)
	}

	return ret
}

func selectFields(prefix string, fields []riskv1.Event_Field) []string {
	ret := make([]string, 0, 2*len(fields))
	for i, field := range fields {
		fc := fieldCols[field]
		ret = append(ret,
			fmt.Sprintf("CAST(e.%s AS VARCHAR) AS %s%d", fc.col, prefix, i),
			fmt.Sprintf("CAST(e.%s AS VARCHAR) AS %sn%d", fc.nameCol(), prefix, i))
	}

	return ret
}

func fieldNames(prefix string, fields []riskv1.Event_Field) []string {
	ret := make([]string, 0, 2*len(fields))
	for i := range fields {
		ret = append(ret, fmt.Sprintf("%s%d", prefix, i), fmt.Sprintf("%sn%d", prefix, i))
	}

	return ret
}

func fieldKeys(prefix string, n int) []string {
	ret := make([]string, 0, n)
	for i := range n {
		ret = append(ret, fmt.Sprintf("%s%d", prefix, i))
	}

	return ret
}

func selectRefs() []string {
	ret := make([]string, 0, len(refCols))
	for _, col := range refCols {
		ret = append(ret, "e."+col)
	}

	return ret
}

func joinCols(args ...[]string) string {
	var ret []string
	for _, arg := range args {
		ret = append(ret, arg...)
	}

	return strings.Join(ret, ", ")
}

func joinKeys(left, right, prefix string, n int) string {
	conds := make([]string, 0, n)
	for _, key := range fieldKeys(prefix, n) {
		conds = append(conds, fmt.Sprintf("%s.%s = %s.%s", left, key, right, key))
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

func compile(spec *riskv1.DetectionRule_Spec, mc *matchCtx, lo, hi time.Time, groups ...string) (*compiled, error) {
	switch spec.Type.(type) {
	case *riskv1.DetectionRule_Spec_Threshold_:
		return compileThreshold(spec, mc, lo, hi, groups)
	case *riskv1.DetectionRule_Spec_NewValue_:
		return compileNewValue(spec, mc, lo, hi, groups)
	case *riskv1.DetectionRule_Spec_Sequence_:
		return compileSequence(spec, mc, lo, hi, groups)
	case *riskv1.DetectionRule_Spec_ImpossibleTravel_:
		return compileImpossibleTravel(spec, mc, lo, hi, groups)
	default:
		return nil, errors.Errorf("Unsupported DetectionRule type")
	}
}

func compileThreshold(spec *riskv1.DetectionRule_Spec, mc *matchCtx, lo, hi time.Time,
	groups []string) (*compiled, error) {
	threshold := spec.GetThreshold()
	window := riskutils.GetWindow(spec)
	groupBy := getGroupFields(spec)

	q, err := newRuleQuery(spec, mc, lo, hi, window, groupBy)
	if err != nil {
		return nil, err
	}
	q.setGroups(groupBy, groups)

	var fields, counts, countNames []string
	conds := []string{fmt.Sprintf("ts >= %s", q.lo), fmt.Sprintf("c >= %d", threshold.MinCount)}
	groupConds := []string{fmt.Sprintf("MAX(e.ts) >= %s", q.lo), fmt.Sprintf("COUNT(*) >= %d", threshold.MinCount)}
	for i, item := range threshold.DistinctCounts {
		groupConds = append(groupConds, fmt.Sprintf("COUNT(DISTINCT e.%s) >= %d", fieldCols[item.Field].col, item.Min))
		fields = append(fields, fmt.Sprintf("e.%s AS d%d", fieldCols[item.Field].col, i))
		counts = append(counts, fmt.Sprintf("COUNT(DISTINCT d%d) OVER win AS c%d", i, i))
		countNames = append(countNames, fmt.Sprintf("c%d", i))
		conds = append(conds, fmt.Sprintf("c%d >= %d", i, item.Min))
	}
	for i, item := range threshold.Sums {
		col := measureCols[item.Measure]
		groupConds = append(groupConds, fmt.Sprintf("SUM(e.%s) >= %d", col, item.Min))
		fields = append(fields, fmt.Sprintf("e.%s AS m%d", col, i))
		counts = append(counts, fmt.Sprintf("SUM(m%d) OVER win AS s%d", i, i))
		countNames = append(countNames, fmt.Sprintf("CAST(least(s%d, %d) AS UBIGINT)", i, uint64(riskutils.MaxMeasure)))
		conds = append(conds, fmt.Sprintf("s%d >= %d", i, item.Min))
	}

	var groupCols []string
	for i, field := range groupBy {
		groupCols = append(groupCols, fmt.Sprintf("CAST(e.%s AS VARCHAR) AS g%d", fieldCols[field].col, i))
	}
	keys := strings.Join(fieldKeys("g", len(groupBy)), ", ")

	query := fmt.Sprintf(`WITH s AS (SELECT %s FROM %s WHERE %s),
g AS (SELECT %s FROM %s WHERE %s GROUP BY ALL HAVING %s),
w AS (
	SELECT %s FROM s SEMI JOIN g USING (%s)
	WINDOW win AS (PARTITION BY %s ORDER BY ts RANGE BETWEEN %s PRECEDING AND CURRENT ROW)
)
SELECT %s FROM w WHERE %s ORDER BY ts, id`,
		joinCols([]string{"e.id", "e.ts"}, selectFields("g", groupBy), selectRefs(), fields),
		q.from(), q.where,
		strings.Join(groupCols, ", "), q.from(), q.where, strings.Join(groupConds, " AND "),
		joinCols([]string{"*", "COUNT(*) OVER win AS c", "MIN(ts) OVER win AS first_at"}, counts),
		keys, keys,
		intervalLiteral(window-time.Microsecond),
		joinCols([]string{"id", "ts", "first_at", "c"}, countNames, fieldNames("g", groupBy), refCols),
		strings.Join(conds, " AND "))

	return &compiled{
		query: query,
		args:  q.args,
		scan: func(rows *sql.Rows) (*match, error) {
			ret := &match{}
			vals := newFieldValues(groupBy)
			res := &riskv1.Detection_Status_Threshold{}
			for _, item := range threshold.DistinctCounts {
				res.DistinctCounts = append(res.DistinctCounts, &riskv1.Detection_Status_Threshold_DistinctCount{
					Field: item.Field,
				})
			}
			for _, item := range threshold.Sums {
				res.Sums = append(res.Sums, &riskv1.Detection_Status_Threshold_Sum{
					Measure: item.Measure,
				})
			}

			refDests, setRefs := scanRefs(&ret.refs)

			var id string
			dests := []any{&id, &ret.at, &ret.firstAt, &res.Count}
			for _, item := range res.DistinctCounts {
				dests = append(dests, &item.Count)
			}
			for _, item := range res.Sums {
				dests = append(dests, &item.Value)
			}
			dests = append(dests, getFieldDests(vals)...)
			dests = append(dests, refDests...)

			if err := rows.Scan(dests...); err != nil {
				return nil, err
			}

			setRefs()
			ret.refs.mask(groupBy)
			ret.eventIDs = []string{id}
			ret.groupKey = getGroupKey(vals)
			res.WindowStartAt = pbutils.Timestamp(ret.firstAt)
			ret.status = &riskv1.Detection_Status{
				GroupBy: toFieldValues(vals),
				Type: &riskv1.Detection_Status_Threshold_{
					Threshold: res,
				},
			}

			return ret, nil
		},
	}, nil
}

func compileNewValue(spec *riskv1.DetectionRule_Spec, mc *matchCtx, lo, hi time.Time,
	groups []string) (*compiled, error) {
	nv := spec.GetNewValue()
	learningPeriod := riskutils.GetLearningPeriod(nv)
	groupBy := getGroupFields(spec)
	nGroup, nValue := len(groupBy), len(nv.Fields)

	q, err := newRuleQuery(spec, mc, lo, hi, learningPeriod,
		append(append([]riskv1.Event_Field{}, groupBy...), nv.Fields...))
	if err != nil {
		return nil, err
	}
	q.setGroups(groupBy, groups)

	exceptions, err := q.exceptions(spec)
	if err != nil {
		return nil, err
	}

	from := q.from()
	keys := append(fieldKeys("g", nGroup), fieldKeys("v", nValue)...)

	var histSel []string
	for i, field := range groupBy {
		histSel = append(histSel, fmt.Sprintf("CAST(e.%s AS VARCHAR) AS g%d", fieldCols[field].col, i))
	}
	for i, field := range nv.Fields {
		histSel = append(histSel, fmt.Sprintf("CAST(e.%s AS VARCHAR) AS v%d", fieldCols[field].col, i))
	}

	learningStart := fmt.Sprintf("cur.ts - %s", intervalLiteral(learningPeriod))

	query := fmt.Sprintf(`WITH cur AS (
	SELECT %s FROM %s WHERE %s AND e.ts >= %s
	QUALIFY row_number() OVER (PARTITION BY %s ORDER BY e.ts, e.id) = 1
), hist AS (
	SELECT %s, CAST(e.ts AS DATE) AS d, MAX(e.ts) AS mx,
		MAX(e.ts) FILTER (WHERE e.ts < %s) AS prev_mx
	FROM %s WHERE %s AND (%s) IN (SELECT (%s) FROM cur) GROUP BY ALL
), days AS (
	SELECT %s, d, MAX(mx) AS mx FROM hist GROUP BY ALL
)
SELECT %s FROM cur
WHERE NOT cur.is_ignored AND NOT EXISTS (SELECT 1 FROM hist WHERE %s AND %s AND hist.prev_mx >= %s)
AND (SELECT COUNT(*) FROM days WHERE %s AND days.mx >= %s AND days.d < CAST(cur.ts AS DATE)) >= %d
ORDER BY cur.ts, cur.id`,
		joinCols([]string{"e.id", "e.ts", exceptions + " AS is_ignored"},
			selectFields("g", groupBy), selectFields("v", nv.Fields), selectRefs()),
		from, q.where, q.lo, strings.Join(keys, ", "),
		strings.Join(histSel, ", "), q.lo, from, q.where,
		strings.Join(fieldKeys("g", nGroup), ", "), strings.Join(fieldKeys("g", nGroup), ", "),
		strings.Join(fieldKeys("g", nGroup), ", "),
		joinCols([]string{"id", "ts"}, fieldNames("g", groupBy), fieldNames("v", nv.Fields), refCols),
		joinKeys("hist", "cur", "g", nGroup), joinKeys("hist", "cur", "v", nValue), learningStart,
		joinKeys("days", "cur", "g", nGroup), learningStart, riskutils.GetMinActiveDays(nv))

	return &compiled{
		query: query,
		args:  q.args,
		scan: func(rows *sql.Rows) (*match, error) {
			ret := &match{}
			vals := newFieldValues(groupBy)
			values := newFieldValues(nv.Fields)
			var id string

			refDests, setRefs := scanRefs(&ret.refs)

			dests := []any{&id, &ret.at}
			dests = append(dests, getFieldDests(vals)...)
			dests = append(dests, getFieldDests(values)...)
			dests = append(dests, refDests...)

			if err := rows.Scan(dests...); err != nil {
				return nil, err
			}

			setRefs()
			ret.refs.mask(groupBy)
			ret.firstAt = ret.at
			ret.eventIDs = []string{id}
			ret.groupKey = getGroupKey(vals)
			ret.status = &riskv1.Detection_Status{
				GroupBy: toFieldValues(vals),
				Type: &riskv1.Detection_Status_NewValue_{
					NewValue: &riskv1.Detection_Status_NewValue{
						Values: []*riskv1.Detection_Status_NewValue_Value{
							{
								Fields: toFieldValues(values),
								SeenAt: pbutils.Timestamp(ret.at),
							},
						},
					},
				},
			}

			return ret, nil
		},
	}, nil
}

func intervalLiteral(d time.Duration) string {
	return fmt.Sprintf("INTERVAL '%d microseconds'", d.Microseconds())
}

func compileSequence(spec *riskv1.DetectionRule_Spec, mc *matchCtx, lo, hi time.Time,
	groups []string) (*compiled, error) {
	seq := spec.GetSequence()
	window := riskutils.GetWindow(spec)
	groupBy := getGroupFields(spec)

	q, err := newRuleQuery(spec, mc, lo, hi, window, groupBy)
	if err != nil {
		return nil, err
	}
	q.setGroups(groupBy, groups)

	first, err := q.filter(seq.First)
	if err != nil {
		return nil, err
	}
	last, err := q.filter(seq.Last)
	if err != nil {
		return nil, err
	}

	keys := strings.Join(fieldKeys("g", len(groupBy)), ", ")

	query := fmt.Sprintf(`WITH m AS (
	SELECT %s FROM %s WHERE %s
), s AS (
	SELECT *, is_first AND NOT is_last AS is_step, CASE WHEN is_first AND NOT is_last THEN ts END AS step_ts
	FROM m WHERE is_first OR is_last
), t AS (
	SELECT *, count_if(is_last) OVER (PARTITION BY %s ORDER BY ts
			RANGE BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW) AS nle,
		count_if(is_last) OVER (PARTITION BY %s, ts) AS ties
	FROM s
), seg AS (
	SELECT *, CASE WHEN is_last THEN nle - ties ELSE nle END AS n, is_step AND ties = 0 AS is_counted FROM t
), w AS (
	SELECT *, COALESCE(count_if(is_counted) OVER win, 0) AS c,
		MIN(CASE WHEN is_counted THEN step_ts END) OVER win AS first_at FROM seg
	WINDOW win AS (PARTITION BY %s, n ORDER BY ts
		RANGE BETWEEN %s PRECEDING AND INTERVAL '1 microsecond' PRECEDING)
)
SELECT %s FROM w WHERE is_last AND ts >= %s AND c >= %d ORDER BY ts, id`,
		joinCols([]string{
			"e.id", "e.ts",
			fmt.Sprintf("COALESCE(%s, false) AS is_last", last),
			fmt.Sprintf("COALESCE(%s, false) AS is_first", first),
		}, selectFields("g", groupBy), selectRefs()),
		q.from(), q.where,
		keys, keys, keys, intervalLiteral(window),
		joinCols([]string{"id", "ts", "first_at", "c"}, fieldNames("g", groupBy), refCols),
		q.lo, riskutils.GetMinFirstCount(seq))

	return &compiled{
		query: query,
		args:  q.args,
		scan: func(rows *sql.Rows) (*match, error) {
			ret := &match{}
			vals := newFieldValues(groupBy)
			res := &riskv1.Detection_Status_Sequence{}

			refDests, setRefs := scanRefs(&ret.refs)

			var id string
			dests := []any{&id, &ret.at, &ret.firstAt, &res.FirstCount}
			dests = append(dests, getFieldDests(vals)...)
			dests = append(dests, refDests...)

			if err := rows.Scan(dests...); err != nil {
				return nil, err
			}

			setRefs()
			ret.refs.mask(groupBy)
			ret.eventIDs = []string{id}
			ret.groupKey = getGroupKey(vals)
			res.FirstAt = pbutils.Timestamp(ret.firstAt)
			ret.status = &riskv1.Detection_Status{
				GroupBy: toFieldValues(vals),
				Type: &riskv1.Detection_Status_Sequence_{
					Sequence: res,
				},
			}

			return ret, nil
		},
	}, nil
}

func getTravelConds() []string {
	return []string{
		fmt.Sprintf("e.kind = %d", riskv1.Event_AUTHENTICATION),
		fmt.Sprintf("e.outcome = %d", riskv1.Event_SUCCESS),
		"e.lat IS NOT NULL", "e.lon IS NOT NULL",
	}
}

func compileImpossibleTravel(spec *riskv1.DetectionRule_Spec, mc *matchCtx, lo, hi time.Time,
	groups []string) (*compiled, error) {
	travel := spec.GetImpossibleTravel()
	lookback := riskutils.GetTravelLookback(travel)
	fields := getGroupFields(spec)

	q, err := newRuleQuery(spec, mc, lo, hi, lookback, fields, getTravelConds()...)
	if err != nil {
		return nil, err
	}
	q.setGroups(fields, groups)

	var notNull string
	for i := range fields {
		notNull += fmt.Sprintf(" AND g%d IS NOT NULL", i)
	}

	locationCols := []string{"ts", "source_ip", "country", "lat", "lon", "radius"}
	var prev, prevCols []string
	for _, col := range locationCols {
		prev = append(prev, fmt.Sprintf("lag(%s) OVER w AS p_%s", col, col))
		prevCols = append(prevCols, "p_"+col)
	}

	const distance = `12742 * asin(sqrt(least(1, greatest(0, pow(sin(radians(lat - p_lat) / 2), 2) +
	cos(radians(p_lat)) * cos(radians(lat)) * pow(sin(radians(lon - p_lon) / 2), 2)))))`

	query := fmt.Sprintf(`WITH s AS (
	SELECT %s FROM %s WHERE %s
), p AS (
	SELECT *, lag(id) OVER w AS p_id, %s FROM s WINDOW w AS (PARTITION BY g0 ORDER BY ts, id)
), d AS (
	SELECT *, greatest(%s - COALESCE(radius, 0) - COALESCE(p_radius, 0), 0) AS dist,
		(epoch_us(ts) - epoch_us(p_ts)) / 1000000.0 AS secs
	FROM p WHERE p_id IS NOT NULL AND ts >= %s AND ts - p_ts <= %s
)
SELECT %s FROM d WHERE dist >= %d AND dist * 3600 > %d * secs%s
ORDER BY ts, id`,
		joinCols([]string{"e.id", "e.ts", "e.country", "e.lat", "e.lon", "e.radius"}, selectFields("g", fields), selectRefs()),
		q.from(), q.where,
		strings.Join(prev, ", "), distance, q.lo, intervalLiteral(lookback),
		joinCols([]string{"id", "p_id"}, locationCols, prevCols, []string{"dist", "secs"}, fieldNames("g", fields), refCols),
		riskutils.GetMinDistanceKm(travel), riskutils.GetMaxSpeedKmh(travel), notNull)

	return &compiled{
		query: query,
		args:  q.args,
		scan: func(rows *sql.Rows) (*match, error) {
			ret := &match{}
			groupBy := newFieldValues(fields)
			var id, prevID string
			var to, from location
			var dist, secs float64

			refDests, setRefs := scanRefs(&ret.refs)

			dests := []any{&id, &prevID}
			dests = append(dests, to.dests()...)
			dests = append(dests, from.dests()...)
			dests = append(dests, &dist, &secs)
			dests = append(dests, getFieldDests(groupBy)...)
			dests = append(dests, refDests...)

			if err := rows.Scan(dests...); err != nil {
				return nil, err
			}

			setRefs()
			ret.refs.mask(fields)
			ret.at, ret.firstAt = to.ts, from.ts
			ret.eventIDs = []string{prevID, id}
			ret.groupKey = getGroupKey(groupBy)

			res := &riskv1.Detection_Status_ImpossibleTravel{
				From:       from.toProto(),
				To:         to.toProto(),
				DistanceKm: uint32(math.Round(dist)),
			}
			if secs > 0 {
				res.SpeedKmh = proto.Uint32(uint32(min(math.Round(dist*3600/secs), math.MaxUint32)))
			}
			ret.status = &riskv1.Detection_Status{
				GroupBy: toFieldValues(groupBy),
				Type: &riskv1.Detection_Status_ImpossibleTravel_{
					ImpossibleTravel: res,
				},
			}

			return ret, nil
		},
	}, nil
}

type location struct {
	ts       time.Time
	sourceIP sql.NullString
	country  sql.NullString
	lat      sql.NullFloat64
	lon      sql.NullFloat64
	radius   sql.NullFloat64
}

func (l *location) dests() []any {
	return []any{&l.ts, &l.sourceIP, &l.country, &l.lat, &l.lon, &l.radius}
}

func (l *location) toProto() *riskv1.Detection_Status_ImpossibleTravel_Location {
	return &riskv1.Detection_Status_ImpossibleTravel_Location{
		CreatedAt: pbutils.Timestamp(l.ts),
		SourceIP:  l.sourceIP.String,
		Country:   l.country.String,
		Coordinates: &corev1.GeoIP_Coordinates{
			Latitude:       l.lat.Float64,
			Longitude:      l.lon.Float64,
			AccuracyRadius: l.radius.Float64,
		},
	}
}
