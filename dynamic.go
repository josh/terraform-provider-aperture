package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

var errUnknown = errors.New("value is not known yet")

// restoreSecrets swaps the gateway's keyid previews in live back to the
// secrets they stand for in prior, wherever the preview matches.
func restoreSecrets(live, prior any) any {
	switch l := live.(type) {
	case map[string]any:
		p, _ := prior.(map[string]any)
		out := make(map[string]any, len(l))
		for k, v := range l {
			out[k] = restoreSecrets(v, p[k])
		}
		return out
	case []any:
		p, _ := prior.([]any)
		out := make([]any, len(l))
		for i, v := range l {
			var pv any
			if i < len(p) {
				pv = p[i]
			}
			out[i] = restoreSecrets(v, pv)
		}
		return out
	case string:
		if p, ok := prior.(string); ok && strings.HasPrefix(l, "keyid:") && previewMatches(l, p) {
			return p
		}
	}
	return live
}

func previewMatches(keyid, secret string) bool {
	if keyid == secret {
		return true
	}
	head, tail, ok := strings.Cut(keyid[strings.LastIndex(keyid, ":")+1:], "..")
	return ok && strings.HasPrefix(secret, head) && strings.HasSuffix(secret, tail)
}

// fromJSONLike converts v into a framework value. Any subtree equal to the
// matching part of prior is returned as that prior value, type included, so
// a refresh never turns a list into a tuple or reparses a number.
func fromJSONLike(v any, prior attr.Value) (attr.Value, error) {
	if d, ok := prior.(basetypes.DynamicValue); ok {
		prior = d.UnderlyingValue()
	}
	if prior != nil {
		if pj, err := toJSON(prior); err == nil && jsonEqual(pj, v) {
			return prior, nil
		}
	}
	switch v := v.(type) {
	case nil:
		return types.DynamicNull(), nil
	case bool:
		return types.BoolValue(v), nil
	case string:
		return types.StringValue(v), nil
	case float64:
		return types.NumberValue(big.NewFloat(v)), nil
	case json.Number:
		f, _, err := big.ParseFloat(string(v), 10, 512, big.ToNearestEven)
		if err != nil {
			return nil, err
		}
		return types.NumberValue(f), nil
	case []any:
		var priorElems []attr.Value
		switch p := prior.(type) {
		case basetypes.TupleValue:
			priorElems = p.Elements()
		case basetypes.ListValue:
			priorElems = p.Elements()
		}
		elems := make([]attr.Value, len(v))
		elemTypes := make([]attr.Type, len(v))
		for i, e := range v {
			var pe attr.Value
			if i < len(priorElems) {
				pe = priorElems[i]
			}
			ev, err := fromJSONLike(e, pe)
			if err != nil {
				return nil, err
			}
			elems[i] = ev
			elemTypes[i] = ev.Type(context.Background())
		}
		out, diags := basetypes.NewTupleValue(elemTypes, elems)
		if diags.HasError() {
			return nil, fmt.Errorf("building tuple: %v", diags)
		}
		return out, nil
	case map[string]any:
		var priorAttrs map[string]attr.Value
		switch p := prior.(type) {
		case basetypes.ObjectValue:
			priorAttrs = p.Attributes()
		case basetypes.MapValue:
			priorAttrs = p.Elements()
		}
		attrs := make(map[string]attr.Value, len(v))
		attrTypes := make(map[string]attr.Type, len(v))
		for k, e := range v {
			ev, err := fromJSONLike(e, priorAttrs[k])
			if err != nil {
				return nil, err
			}
			attrs[k] = ev
			attrTypes[k] = ev.Type(context.Background())
		}
		out, diags := basetypes.NewObjectValue(attrTypes, attrs)
		if diags.HasError() {
			return nil, fmt.Errorf("building object: %v", diags)
		}
		return out, nil
	}
	return nil, fmt.Errorf("unsupported JSON value %T", v)
}

func toJSON(v attr.Value) (any, error) {
	if v == nil || v.IsNull() {
		return nil, nil
	}
	if v.IsUnknown() {
		return nil, errUnknown
	}
	switch v := v.(type) {
	case basetypes.DynamicValue:
		if v.IsUnderlyingValueUnknown() {
			return nil, errUnknown
		}
		return toJSON(v.UnderlyingValue())
	case basetypes.ObjectValue:
		return mapToJSON(v.Attributes())
	case basetypes.MapValue:
		return mapToJSON(v.Elements())
	case basetypes.TupleValue:
		return sliceToJSON(v.Elements())
	case basetypes.ListValue:
		return sliceToJSON(v.Elements())
	case basetypes.SetValue:
		return sliceToJSON(v.Elements())
	case basetypes.StringValue:
		return v.ValueString(), nil
	case basetypes.BoolValue:
		return v.ValueBool(), nil
	case basetypes.NumberValue:
		f := v.ValueBigFloat()
		if f.IsInt() {
			return json.Number(f.Text('f', 0)), nil
		}
		return json.Number(f.Text('g', -1)), nil
	case basetypes.Int64Value:
		return v.ValueInt64(), nil
	case basetypes.Float64Value:
		return v.ValueFloat64(), nil
	}
	return nil, fmt.Errorf("unsupported value type %T", v)
}

func mapToJSON(elems map[string]attr.Value) (map[string]any, error) {
	out := make(map[string]any, len(elems))
	for k, e := range elems {
		j, err := toJSON(e)
		if err != nil {
			return nil, err
		}
		out[k] = j
	}
	return out, nil
}

func sliceToJSON(elems []attr.Value) ([]any, error) {
	out := make([]any, len(elems))
	for i, e := range elems {
		j, err := toJSON(e)
		if err != nil {
			return nil, err
		}
		out[i] = j
	}
	return out, nil
}

func jsonEqual(a, b any) bool {
	return reflect.DeepEqual(canonical(a), canonical(b))
}

func canonical(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		return v
	}
	return out
}

func decodeJSON(s string) (any, error) {
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}
