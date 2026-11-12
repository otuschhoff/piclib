package main

import "reflect"

func typeName(t reflect.Type) string {
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int64, reflect.Float64:
		return "number"
	case reflect.Struct:
		return t.Name()
	case reflect.Pointer:
		return typeName(t.Elem()) + " | null"
	case reflect.Slice:
		return typeName(t.Elem()) + "[]"
	default:
		panic("unsupported contract type: " + t.String())
	}
}

func parseValue(t reflect.Type, expression string) string {
	switch t.Kind() {
	case reflect.String:
		return "stringValue(" + expression + ")"
	case reflect.Bool:
		return "booleanValue(" + expression + ")"
	case reflect.Int, reflect.Int64:
		return "integerValue(" + expression + ")"
	case reflect.Float64:
		return "finiteValue(" + expression + ")"
	case reflect.Struct:
		return "parse" + t.Name() + "(" + expression + ")"
	case reflect.Pointer:
		return expression + " === null ? null : " + parseValue(t.Elem(), expression)
	case reflect.Slice:
		return "arrayValue(" + expression + ").map((item) => " + parseValue(t.Elem(), "item") + ")"
	default:
		panic("unsupported contract parser: " + t.String())
	}
}
