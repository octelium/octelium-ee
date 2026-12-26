// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package risk

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/ast"
	"cel.dev/cel-go/common/operators"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/riskv1"
	"github.com/octelium/octelium/cluster/common/celengine/cellib"
	"github.com/pkg/errors"
	"google.golang.org/protobuf/reflect/protoreflect"
)

const maxEnumNames = 20

type matchInput struct {
	messages    map[string]protoreflect.MessageDescriptor
	unavailable []protoreflect.FullName
}

var ruleMatchInput = &matchInput{
	messages: map[string]protoreflect.MessageDescriptor{
		"accessLog":         (&corev1.AccessLog{}).ProtoReflect().Descriptor(),
		"authenticationLog": (&enterprisev1.AuthenticationLog{}).ProtoReflect().Descriptor(),
		"auditLog":          (&enterprisev1.AuditLog{}).ProtoReflect().Descriptor(),
	},
	unavailable: []protoreflect.FullName{
		"octelium.api.main.core.v1.AccessLog.Entry.Info.HTTP.Request.body",
		"octelium.api.main.core.v1.AccessLog.Entry.Info.HTTP.Request.bodyMap",
		"octelium.api.main.core.v1.AccessLog.Entry.Info.HTTP.Request.headers",
		"octelium.api.main.core.v1.AccessLog.Entry.Info.HTTP.Response.body",
		"octelium.api.main.core.v1.AccessLog.Entry.Info.HTTP.Response.bodyMap",
		"octelium.api.main.core.v1.AccessLog.Entry.Info.HTTP.Response.headers",
		"octelium.api.main.core.v1.AccessLog.Entry.Info.SSH.sessionRequestExec",
		"octelium.api.main.core.v1.AccessLog.Entry.Info.Postgres.query",
		"octelium.api.main.core.v1.AccessLog.Entry.Info.Postgres.parse",
		"octelium.api.main.core.v1.AccessLog.Entry.Info.MySQL.query",
		"octelium.api.main.core.v1.AccessLog.Entry.Info.MySQL.prepareStatement",
		"octelium.api.main.core.v1.Session.Status.Authentication.Info.External.attrs",
	},
}

var policyMatchInput = &matchInput{
	messages: map[string]protoreflect.MessageDescriptor{
		"detection": (&riskv1.Detection{}).ProtoReflect().Descriptor(),
		"user":      (&corev1.User{}).ProtoReflect().Descriptor(),
		"session":   (&corev1.Session{}).ProtoReflect().Descriptor(),
	},
	unavailable: []protoreflect.FullName{
		"octelium.api.main.risk.v1.Detection.Status.triage",
		"octelium.api.main.risk.v1.Detection.Status.responses",
	},
}

type matchType string

const (
	matchTypeAny     matchType = ""
	matchTypeObject  matchType = "an object"
	matchTypeMap     matchType = "a map"
	matchTypeList    matchType = "a list"
	matchTypeString  matchType = "a string"
	matchTypeNumber  matchType = "a number"
	matchTypeBoolean matchType = "a boolean"
)

type matchNode struct {
	path   string
	md     protoreflect.MessageDescriptor
	fd     protoreflect.FieldDescriptor
	isItem bool
}

func newMatchNode(path string, fd protoreflect.FieldDescriptor, isItem bool) *matchNode {
	return &matchNode{
		path:   path,
		md:     fd.Message(),
		fd:     fd,
		isItem: isItem,
	}
}

func (n *matchNode) getType() matchType {
	switch {
	case n.fd == nil:
		return matchTypeObject
	case n.fd.IsMap():
		return matchTypeMap
	case n.fd.IsList() && !n.isItem:
		return matchTypeList
	case n.md != nil:
		return getMessageType(n.md)
	}

	return getKindType(n.fd.Kind())
}

func getMessageType(md protoreflect.MessageDescriptor) matchType {
	switch md.FullName() {
	case "google.protobuf.Timestamp", "google.protobuf.Duration", "google.protobuf.FieldMask":
		return matchTypeString
	case "google.protobuf.Struct", "google.protobuf.Value", "google.protobuf.ListValue", "google.protobuf.Any":
		return matchTypeAny
	case "google.protobuf.BoolValue", "google.protobuf.StringValue", "google.protobuf.BytesValue",
		"google.protobuf.Int32Value", "google.protobuf.Int64Value", "google.protobuf.UInt32Value",
		"google.protobuf.UInt64Value", "google.protobuf.FloatValue", "google.protobuf.DoubleValue":
		return getKindType(md.Fields().ByNumber(1).Kind())
	default:
		return matchTypeObject
	}
}

func getKindType(kind protoreflect.Kind) matchType {
	switch kind {
	case protoreflect.BoolKind:
		return matchTypeBoolean
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind,
		protoreflect.Uint32Kind, protoreflect.Fixed32Kind, protoreflect.FloatKind, protoreflect.DoubleKind:
		return matchTypeNumber
	default:
		return matchTypeString
	}
}

func getLiteralType(val ref.Val) matchType {
	switch val.(type) {
	case types.String:
		return matchTypeString
	case types.Int, types.Uint, types.Double:
		return matchTypeNumber
	case types.Bool:
		return matchTypeBoolean
	default:
		return matchTypeAny
	}
}

func (i *matchInput) check(exp string) error {
	env, err := cel.NewEnv(cellib.CELLib())
	if err != nil {
		return err
	}

	parsed, iss := env.Parse(exp)
	if iss.Err() != nil {
		return iss.Err()
	}

	var ret error
	ast.PostOrderVisit(parsed.NativeRep().Expr(), ast.NewExprVisitor(func(e ast.Expr) {
		if ret == nil {
			ret = i.checkExpr(e)
		}
	}))

	return ret
}

func (i *matchInput) checkExpr(e ast.Expr) error {
	if e.Kind() != ast.CallKind {
		_, err := i.resolve(e)
		return err
	}

	call := e.AsCall()
	args := call.Args()

	switch call.FunctionName() {
	case operators.Index:
		_, err := i.resolve(e)
		return err
	case operators.In:
		if args[1].Kind() != ast.ListKind {
			return nil
		}
		for _, item := range args[1].AsList().Elements() {
			if err := i.checkLiteral(args[0], item, true); err != nil {
				return err
			}
		}
		return nil
	case operators.Equals, operators.NotEquals:
		if err := i.checkLiteral(args[0], args[1], true); err != nil {
			return err
		}
		return i.checkLiteral(args[1], args[0], true)
	case operators.Less, operators.LessEquals, operators.Greater, operators.GreaterEquals:
		if err := i.checkLiteral(args[0], args[1], false); err != nil {
			return err
		}
		return i.checkLiteral(args[1], args[0], false)
	default:
		return nil
	}
}

func (i *matchInput) resolve(e ast.Expr) (*matchNode, error) {
	switch e.Kind() {
	case ast.IdentKind:
		if e.AsIdent() == "ctx" {
			return &matchNode{path: "ctx"}, nil
		}
	case ast.SelectKind:
		node, err := i.resolve(e.AsSelect().Operand())
		if err != nil || node == nil {
			return nil, err
		}
		return i.getField(node, e.AsSelect().FieldName())
	case ast.CallKind:
		call := e.AsCall()
		if call.FunctionName() != operators.Index {
			return nil, nil
		}
		node, err := i.resolve(call.Args()[0])
		if err != nil || node == nil {
			return nil, err
		}

		key := call.Args()[1]
		switch node.getType() {
		case matchTypeList:
			return newMatchNode(node.path+"[]", node.fd, true), nil
		case matchTypeMap:
			return newMatchNode(node.path+"[]", node.fd.MapValue(), false), nil
		case matchTypeObject:
			if key.Kind() != ast.LiteralKind {
				return nil, nil
			}
			if name, ok := key.AsLiteral().(types.String); ok {
				return i.getField(node, string(name))
			}
		}
	}

	return nil, nil
}

func (i *matchInput) getField(node *matchNode, name string) (*matchNode, error) {
	path := fmt.Sprintf("%s.%s", node.path, name)

	if node.md == nil && node.fd == nil {
		md, ok := i.messages[name]
		if !ok {
			return nil, errors.Errorf("Unknown field %s. ctx only has %s",
				path, strings.Join(slices.Sorted(maps.Keys(i.messages)), ", "))
		}
		return &matchNode{path: path, md: md}, nil
	}

	switch typ := node.getType(); typ {
	case matchTypeAny:
		return nil, nil
	case matchTypeMap:
		return newMatchNode(path, node.fd.MapValue(), false), nil
	case matchTypeObject:
		fd := node.md.Fields().ByJSONName(name)
		if fd == nil {
			return nil, errors.Errorf("Unknown field %s", path)
		}
		if slices.Contains(i.unavailable, fd.FullName()) {
			return nil, errors.Errorf("The field %s is not available to the expressions", path)
		}
		return newMatchNode(path, fd, false), nil
	default:
		return nil, errors.Errorf("Unknown field %s. %s is %s", path, node.path, typ)
	}
}

func (i *matchInput) checkLiteral(field, literal ast.Expr, isEqual bool) error {
	if literal.Kind() != ast.LiteralKind {
		return nil
	}

	node, err := i.resolve(field)
	if err != nil || node == nil {
		return err
	}

	typ, literalType := node.getType(), getLiteralType(literal.AsLiteral())
	switch {
	case typ == matchTypeAny || literalType == matchTypeAny:
		return nil
	case typ == matchTypeString && literalType == matchTypeNumber && isLargeInteger(node.fd):
		return errors.Errorf("%s is a string. Use int(%s) to compare it with a number", node.path, node.path)
	case typ != literalType:
		return errors.Errorf("%s is %s. It cannot be compared with %s", node.path, typ, literalType)
	}

	if !isEqual || node.fd.Kind() != protoreflect.EnumKind {
		return nil
	}

	return checkEnum(node, string(literal.AsLiteral().(types.String)))
}

func isLargeInteger(fd protoreflect.FieldDescriptor) bool {
	switch fd.Kind() {
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind,
		protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return true
	default:
		return false
	}
}

func checkEnum(node *matchNode, name string) error {
	values := node.fd.Enum().Values()
	if values.ByName(protoreflect.Name(name)) != nil {
		return nil
	}

	if values.Len() > maxEnumNames {
		return errors.Errorf("%s is never %q", node.path, name)
	}

	names := make([]string, 0, values.Len())
	for i := 1; i < values.Len(); i++ {
		names = append(names, string(values.Get(i).Name()))
	}

	return errors.Errorf("%s is never %q. It can be %s", node.path, name, strings.Join(names, ", "))
}
