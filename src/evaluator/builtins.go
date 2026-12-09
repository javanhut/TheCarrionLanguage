package evaluator

import (
	"bufio"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/peterh/liner"

	"github.com/javanhut/TheCarrionLanguage/src/modules"
	"github.com/javanhut/TheCarrionLanguage/src/object"
)

var LineReader *liner.State

// Helper function to extract string value from object (handles both direct strings and instance-wrapped strings)
func extractStringBuiltin(obj object.Object) (string, bool) {
	switch v := obj.(type) {
	case *object.String:
		return v.Value, true
	case *object.Instance:
		if value, exists := v.Env.Get("value"); exists {
			if strVal, ok := value.(*object.String); ok {
				return strVal.Value, true
			}
		}
		return "", false
	default:
		return "", false
	}
}

var builtins = map[string]*object.Builtin{
	"len": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) != 1 {
				return newError("wrong number of arguments. got=%d, want=1",
					len(args))
			}
			switch arg := args[0].(type) {
			case *object.String:
				return object.NewInteger(int64(arg.Len()))
			case *object.Array:
				return object.NewInteger(int64(len(arg.Elements)))
			case *object.Tuple:
				return object.NewInteger(int64(len(arg.Elements)))
			case *object.Hash:
				return object.NewInteger(int64(len(arg.Pairs)))
			case *object.Instance:
				// Handle instances based on their grimoire type
				switch arg.Grimoire.Name {
				case "Array":
					if elements, exists := arg.Env.Get("elements"); exists {
						// Check if elements is a direct Array
						if arr, isArray := elements.(*object.Array); isArray {
							return object.NewInteger(int64(len(arr.Elements)))
						}
						// Check if elements is an Instance wrapping an Array
						if elemInstance, isInstance := elements.(*object.Instance); isInstance {
							// Check if it's an Array instance containing value
							if value, valueExists := elemInstance.Env.Get("value"); valueExists {
								if arr, isArray := value.(*object.Array); isArray {
									return object.NewInteger(int64(len(arr.Elements)))
								}
							}
							// Try to see if it's a direct wrapped array
							if elemInstance.Grimoire.Name == "Array" {
								if innerElements, innerExists := elemInstance.Env.Get("elements"); innerExists {
									if arr, isArray := innerElements.(*object.Array); isArray {
										return object.NewInteger(int64(len(arr.Elements)))
									}
								}
							}
						}
					}
					return newError("invalid Array instance: missing or invalid elements")
				case "String":
					if value, exists := arg.Env.Get("value"); exists {
						if str, isString := value.(*object.String); isString {
							return object.NewInteger(int64(str.Len()))
						}
					}
					return newError("invalid String instance: missing value")
				default:
					return newError("len() not supported for %s instances", arg.Grimoire.Name)
				}
			default:
				return newError("argument to `len` not supported, got %s",
					args[0].Type())
			}
		},
	},
	"print": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) == 0 {
				fmt.Println()
				return object.NONE
			}

			// Build the output string from all arguments
			var parts []string
			for _, arg := range args {
				parts = append(parts, arg.Inspect())
			}

			// Join with spaces and print with newline (default behavior)
			output := strings.Join(parts, " ")
			fmt.Println(output)
			return object.NONE
		},
	},
	"printn": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) == 0 {
				return object.NONE
			}

			// Build the output string from all arguments
			var parts []string
			for _, arg := range args {
				parts = append(parts, arg.Inspect())
			}

			// Join with spaces and print without newline
			output := strings.Join(parts, " ")
			fmt.Print(output)
			return object.NONE
		},
	},
	"printend": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) < 1 {
				fmt.Println()
				return object.NONE
			}

			// Default end character is newline
			endChar := "\n"
			printArgs := args

			// Check if the first argument is a hash/map containing end specification
			if len(args) > 0 {
				if hash, ok := args[0].(*object.Hash); ok {
					// Look for "end" key in the hash
					endKey := &object.String{Value: "end"}
					if endPair, exists := hash.Pairs[endKey.HashKey()]; exists {
						if endStr, ok := extractStringBuiltin(endPair.Value); ok {
							endChar = endStr
						}
					}

					// Look for "values" key in the hash for the actual values to print
					valuesKey := &object.String{Value: "values"}
					if valuesPair, exists := hash.Pairs[valuesKey.HashKey()]; exists {
						if array, ok := valuesPair.Value.(*object.Array); ok {
							printArgs = array.Elements
						} else {
							// If values is not an array, treat it as a single value
							printArgs = []object.Object{valuesPair.Value}
						}
					} else {
						// If no values key, print nothing (only apply end character)
						printArgs = []object.Object{}
					}
				}
			}

			// Build the output string from print arguments
			var parts []string
			for _, arg := range printArgs {
				parts = append(parts, arg.Inspect())
			}

			// Join with spaces and print with specified end character
			output := strings.Join(parts, " ")
			fmt.Print(output + endChar)
			return object.NONE
		},
	},

	"input": {
		Fn: func(args ...object.Object) object.Object {
			prompt := ""
			if len(args) > 0 {
				if str, ok := extractStringBuiltin(args[0]); ok {
					prompt = str
				}
			}

			if LineReader != nil {
				userInput, err := LineReader.Prompt(prompt)
				if err != nil {
					return &object.Error{Message: "error reading input: " + err.Error()}
				}

				if userInput != "" {
					LineReader.AppendHistory(userInput)
				}
				return &object.String{Value: userInput}
			}

			fmt.Print(prompt)
			os.Stdout.Sync() // Flush stdout to ensure prompt displays before blocking
			reader := bufio.NewReader(os.Stdin)
			input, err := reader.ReadString('\n')
			if err != nil {
				return &object.Error{Message: "error reading input: " + err.Error()}
			}
			// Remove the trailing newline
			input = strings.TrimSuffix(input, "\n")
			input = strings.TrimSuffix(input, "\r") // Handle Windows line endings
			return &object.String{Value: input}
		},
	},
	"type": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) != 1 {
				return newError("wrong number of arguments. got=%d, want=1", len(args))
			}

			obj := args[0]

			// Use getObjectTypeString to get proper type names for instances
			switch o := obj.(type) {
			case *object.Instance:
				if o.Grimoire != nil {
					return &object.String{Value: o.Grimoire.Name}
				}
				return &object.String{Value: "instance"}
			case *object.Integer:
				return &object.String{Value: "Integer"}
			case *object.Float:
				return &object.String{Value: "Float"}
			case *object.String:
				return &object.String{Value: "String"}
			case *object.Boolean:
				return &object.String{Value: "Boolean"}
			case *object.Array:
				return &object.String{Value: "Array"}
			case *object.Hash:
				return &object.String{Value: "Map"}
			case *object.Tuple:
				return &object.String{Value: "Tuple"}
			case *object.Function:
				return &object.String{Value: "Function"}
			case *object.None:
				return &object.String{Value: "None"}
			case *object.Time:
				return &object.String{Value: "Time"}
			case *object.Duration:
				return &object.String{Value: "Duration"}
			default:
				return &object.String{Value: string(obj.Type())}
			}
		},
	},
	"int": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) != 1 {
				return newError("wrong number of arguments. got=%d, want=1", len(args))
			}

			// Unwrap Instance objects to get the underlying primitive
			arg := args[0]
			if instance, ok := arg.(*object.Instance); ok {
				if value, exists := instance.Env.Get("value"); exists {
					arg = value
				}
			}

			switch typedArg := arg.(type) {
			case *object.String:
				value, err := strconv.Atoi(typedArg.Value)
				if err != nil {
					return newError("cannot convert string to int: %s", err)
				}
				return object.NewInteger(int64(value))
			case *object.Float:
				return object.NewInteger(int64(typedArg.Value))
			case *object.Integer:
				return typedArg
			default:
				return newError("cannot convert %s to int", arg.Type())
			}
		},
	},
	"to_int": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) != 1 {
				return newError("wrong number of arguments. got=%d, want=1", len(args))
			}

			// Unwrap Instance objects to get the underlying primitive
			arg := args[0]
			if instance, ok := arg.(*object.Instance); ok {
				if value, exists := instance.Env.Get("value"); exists {
					arg = value
				}
			}

			switch typedArg := arg.(type) {
			case *object.String:
				value, err := strconv.Atoi(typedArg.Value)
				if err != nil {
					return newError("cannot convert string to int: %s", err)
				}
				return object.NewInteger(int64(value))
			case *object.Float:
				return object.NewInteger(int64(typedArg.Value))
			case *object.Integer:
				return typedArg
			default:
				return newError("cannot convert %s to int", arg.Type())
			}
		},
	},

	"float": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) != 1 {
				return newError("wrong number of arguments. got=%d, want=1", len(args))
			}

			// Unwrap Instance objects to get the underlying primitive
			arg := args[0]
			if instance, ok := arg.(*object.Instance); ok {
				if value, exists := instance.Env.Get("value"); exists {
					arg = value
				}
			}

			switch typedArg := arg.(type) {
			case *object.String:
				value, err := strconv.ParseFloat(typedArg.Value, 64)
				if err != nil {
					return newError("cannot convert string to float: %s", err)
				}
				return &object.Float{Value: value}
			case *object.Integer:
				return &object.Float{Value: float64(typedArg.Value)}
			case *object.Float:
				return typedArg
			default:
				return newError("cannot convert %s to float", arg.Type())
			}
		},
	},
	"str": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) != 1 {
				return newError("wrong number of arguments. got=%d, want=1", len(args))
			}

			// For Instance objects, try to get the underlying primitive value first
			arg := args[0]
			if instance, ok := arg.(*object.Instance); ok {
				if value, exists := instance.Env.Get("value"); exists {
					// Use the underlying primitive's string representation
					primitive := &object.String{Value: value.Inspect()}
					return wrapPrimitiveForBuiltin(primitive)
				}
			}

			// Fallback to using Inspect() on the object directly
			primitive := &object.String{Value: arg.Inspect()}
			// Create a String instance that supports method calls like .lower()
			return wrapPrimitiveForBuiltin(primitive)
		},
	},
	"String": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) != 1 {
				return newError("wrong number of arguments. got=%d, want=1", len(args))
			}

			// Convert input to string value
			var strValue string
			switch arg := args[0].(type) {
			case *object.String:
				strValue = arg.Value
			default:
				strValue = arg.Inspect()
			}

			// Create a String grimoire instance using the grimoire system
			primitive := &object.String{Value: strValue}
			return wrapPrimitiveForBuiltin(primitive)
		},
	},
	"bool": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) != 1 {
				return newError("bool() takes exactly one argument (%d given)", len(args))
			}
			return nativeBoolToBooleanObject(isTruthy(args[0]))
		},
	},

	"list": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) != 1 {
				return newError("list() takes exactly one argument (%d given)", len(args))
			}
			items, ok := iterableItems(args[0])
			if !ok {
				return newError("cannot convert %s to list", getObjectTypeString(args[0]))
			}
			return &object.Array{Elements: slices.Clone(items)}
		},
	},
	"sorted": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) != 1 {
				return newError("sorted() takes exactly one argument (%d given)", len(args))
			}
			items, ok := iterableItems(args[0])
			if !ok {
				return newError("'%s' object is not iterable", getObjectTypeString(args[0]))
			}
			out, err := sortedCopy(items)
			if err != nil {
				return err
			}
			return &object.Array{Elements: out}
		},
	},
	"Lock": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) != 0 {
				return newError("Lock() takes no arguments (%d given)", len(args))
			}
			return object.NewLock()
		},
	},
	"sum": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) < 1 || len(args) > 2 {
				return newError("sum() takes 1 or 2 arguments (%d given)", len(args))
			}
			items, ok := iterableItems(args[0])
			if !ok {
				return newError("'%s' object is not iterable", getObjectTypeString(args[0]))
			}
			var total object.Object = object.NewInteger(0)
			if len(args) == 2 {
				total = args[1]
			}
			for _, item := range items {
				if total = evalInfixExpression("+", total, item, nil, nil, nil); isError(total) {
					return total
				}
			}
			return total
		},
	},
	"any": {
		Fn: func(args ...object.Object) object.Object { return truthReduce("any", true, args) },
	},
	"all": {
		Fn: func(args ...object.Object) object.Object { return truthReduce("all", false, args) },
	},
	"reversed": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) != 1 {
				return newError("reversed() takes exactly one argument (%d given)", len(args))
			}
			items, ok := iterableItems(args[0])
			if !ok {
				return newError("'%s' object is not reversible", getObjectTypeString(args[0]))
			}
			out := slices.Clone(items)
			slices.Reverse(out)
			return &object.Array{Elements: out}
		},
	},
	"zip": {
		Fn: func(args ...object.Object) object.Object {
			seqs := make([][]object.Object, len(args))
			shortest := -1
			for i, a := range args {
				items, ok := iterableItems(a)
				if !ok {
					return newError("zip argument %d is not iterable", i+1)
				}
				seqs[i] = items
				if shortest < 0 || len(items) < shortest {
					shortest = len(items)
				}
			}
			out := make([]object.Object, max(shortest, 0))
			for row := range out {
				tuple := make([]object.Object, len(seqs))
				for col, seq := range seqs {
					tuple[col] = seq[row]
				}
				out[row] = &object.Tuple{Elements: tuple}
			}
			return &object.Array{Elements: out}
		},
	},
	"min": {
		Fn: func(args ...object.Object) object.Object { return extremum("min", -1, args) },
	},
	"round": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) < 1 || len(args) > 2 {
				return newError("round() takes 1 or 2 arguments (%d given)", len(args))
			}
			x := unwrapPrimitive(args[0])
			if !isNumeric(x) {
				return newError("round() requires a number, got %s", getObjectTypeString(args[0]))
			}
			if len(args) == 1 {
				if i, ok := x.(*object.Integer); ok {
					return i
				}
				r := math.RoundToEven(toFloat(x)) // halves go to the even neighbour: round(2.5) == 2
				if math.IsInf(r, 0) || math.IsNaN(r) || r > math.MaxInt64 || r < math.MinInt64 {
					return newError("cannot round %s to an integer", object.FormatFloat(r))
				}
				return object.NewInteger(int64(r))
			}
			nd, ok := unwrapPrimitive(args[1]).(*object.Integer)
			if !ok {
				return newError("round() ndigits must be an integer, got %s", getObjectTypeString(args[1]))
			}
			if i, ok := x.(*object.Integer); ok && nd.Value >= 0 {
				return i
			}
			scale := math.Pow(10, float64(nd.Value))
			return &object.Float{Value: math.RoundToEven(toFloat(x)*scale) / scale}
		},
	},

	"tuple": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) != 1 {
				return newError("wrong number of arguments. got=%d, want=1", len(args))
			}
			switch arg := args[0].(type) {
			case *object.Array:
				return &object.Tuple{Elements: arg.Elements}
			case *object.Tuple:
				return arg
			default:
				return newError("cannot convert %s to tuple", arg.Type())
			}
		},
	},
	"range": {
		Fn: func(args ...object.Object) object.Object {
			var start, stop, step int64

			switch len(args) {
			case 1:
				stopValue, err := extractIntegerValue(args[0])
				if err != nil {
					return newError("argument to `range` must be INTEGER, got=%s", args[0].Type())
				}
				start, stop, step = 0, stopValue, 1
			case 2:
				startValue, err1 := extractIntegerValue(args[0])
				stopValue, err2 := extractIntegerValue(args[1])
				if err1 != nil || err2 != nil {
					return newError(
						"arguments to `range` must be INTEGER, got=%s and %s",
						args[0].Type(),
						args[1].Type(),
					)
				}
				start, stop, step = startValue, stopValue, 1
			case 3:
				startValue, err1 := extractIntegerValue(args[0])
				stopValue, err2 := extractIntegerValue(args[1])
				stepValue, err3 := extractIntegerValue(args[2])
				if err1 != nil || err2 != nil || err3 != nil {
					return newError(
						"arguments to `range` must be INTEGER, got=%s, %s, %s",
						args[0].Type(),
						args[1].Type(),
						args[2].Type(),
					)
				}
				start, stop, step = startValue, stopValue, stepValue
			default:
				return newError("wrong number of arguments. got=%d, want=1..3", len(args))
			}

			if step == 0 {
				return newError("step argument to `range` cannot be zero")
			}

			var elements []object.Object
			if step > 0 {
				for i := start; i < stop; i += step {
					elements = append(elements, object.NewInteger(i))
				}
			} else {
				for i := start; i > stop; i += step {
					elements = append(elements, object.NewInteger(i))
				}
			}

			return &object.Array{Elements: elements}
		},
	},

	"max": {
		Fn: func(args ...object.Object) object.Object { return extremum("max", 1, args) },
	},

	"abs": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) != 1 {
				return newError("abs requires exactly one argument, got %d", len(args))
			}
			switch v := args[0].(type) {
			case *object.Integer:
				if v.Value < 0 {
					return object.NewInteger(-v.Value)
				}
				return v
			case *object.Float:
				if v.Value < 0 {
					return &object.Float{Value: -v.Value}
				}
				return v
			default:
				return newError("abs not supported for type %s", args[0].Type())
			}
		},
	},

	"Error": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) < 1 || len(args) > 2 {
				return newError("Error requires 1 or 2 arguments: name, [message]")
			}
			name, ok := args[0].(*object.String)
			if !ok {
				return newError("Error name must be a string")
			}

			var message string
			if len(args) == 2 {
				msg, ok := args[1].(*object.String)
				if ok {
					message = msg.Value
				}
			}

			return &object.CustomError{
				Name:    name.Value,
				Message: message,
				Details: make(map[string]object.Object),
			}
		},
	},
	"enumerate": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) != 1 {
				return newError("enumerate expects 1 argument, got %d", len(args))
			}

			var elements []object.Object

			switch arg := args[0].(type) {
			case *object.Array:
				elements = arg.Elements
			case *object.String:
				// Convert string to array of character strings
				for _, char := range arg.Value {
					elements = append(elements, &object.String{Value: string(char)})
				}
			case *object.Instance:
				// Handle Array instances
				if arg.Grimoire.Name == "Array" {
					if elementsObj, exists := arg.Env.Get("elements"); exists {
						// Check if elements is a direct Array
						if arr, isArray := elementsObj.(*object.Array); isArray {
							elements = arr.Elements
						} else if elemInstance, isInstance := elementsObj.(*object.Instance); isInstance {
							// Check if it's an Array instance containing value
							if value, valueExists := elemInstance.Env.Get("value"); valueExists {
								if arr, isArray := value.(*object.Array); isArray {
									elements = arr.Elements
								}
							} else if elemInstance.Grimoire.Name == "Array" {
								// Try to see if it's a direct wrapped array
								if innerElements, innerExists := elemInstance.Env.Get("elements"); innerExists {
									if arr, isArray := innerElements.(*object.Array); isArray {
										elements = arr.Elements
									}
								}
							}
						}
					}
					if elements == nil {
						return newError("invalid Array instance: missing or invalid elements")
					}
				} else if arg.Grimoire.Name == "String" {
					// Handle String instances
					if value, exists := arg.Env.Get("value"); exists {
						if str, isString := value.(*object.String); isString {
							for _, char := range str.Value {
								elements = append(elements, &object.String{Value: string(char)})
							}
						}
					}
					if elements == nil {
						return newError("invalid String instance: missing value")
					}
				} else {
					return newError("enumerate expects an array or string, got instance of %s", arg.Grimoire.Name)
				}
			default:
				return newError("enumerate expects an array or string, got %s", args[0].Type())
			}

			var enumerated []object.Object
			for i, elem := range elements {
				tuple := &object.Tuple{
					Elements: []object.Object{
						object.NewInteger(int64(i)),
						elem,
					},
				}
				enumerated = append(enumerated, tuple)
			}

			return &object.Array{Elements: enumerated}
		},
	},

	"pairs": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) < 1 || len(args) > 2 {
				return newError("pairs expects 1 or 2 arguments, got=%d", len(args))
			}
			// The first argument must be a hash.
			hashObj, ok := args[0].(*object.Hash)
			if !ok {
				return newError(
					"pairs expects a HASH as the first argument, got %s",
					args[0].Type(),
				)
			}

			// Determine the filter string if provided.
			filter := ""
			if len(args) == 2 {
				// Handle both raw strings and String instances
				switch arg := args[1].(type) {
				case *object.String:
					filter = arg.Value
				case *object.Instance:
					// Check if it's a String instance
					if arg.Grimoire.Name == "String" {
						if value, exists := arg.Env.Get("value"); exists {
							if str, isString := value.(*object.String); isString {
								filter = str.Value
							}
						}
					} else {
						return newError(
							"pairs second argument must be a STRING filter, got %s instance",
							arg.Grimoire.Name,
						)
					}
				default:
					return newError(
						"pairs second argument must be a STRING filter, got %s",
						args[1].Type(),
					)
				}
			}

			// Iterate over the hash's pairs.
			var result []object.Object
			for _, pair := range hashObj.OrderedPairs() {
				switch filter {
				case "":
					// Default: return both key and value in a tuple.
					result = append(result, &object.Tuple{
						Elements: []object.Object{pair.Key, pair.Value},
					})
				case "key", "k":
					result = append(result, pair.Key)
				case "value", "v":
					result = append(result, pair.Value)
				default:
					return newError(
						"pairs: invalid filter %q; expected 'key', 'value', 'k', or 'v'",
						filter,
					)
				}
			}
			// Return as Array instance so it has access to keys() and values() methods
			arrayResult := &object.Array{Elements: result}

			// Wrap the array as an Array instance if the stdlib is available
			if stdlibEnv != nil {
				if grimObj, ok := stdlibEnv.Get("Array"); ok {
					if grimoire, isGrim := grimObj.(*object.Grimoire); isGrim {
						// Create instance exactly like the normal grimoire constructor
						instance := object.NewInstance(grimoire)

						// Set self reference and elements
						instance.Env.Set("self", instance)
						instance.Env.Set("elements", arrayResult)

						return instance
					}
				}
			}

			// Fallback to raw array if wrapping fails
			return arrayResult
		},
	},
	"is_sametype": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) != 2 {
				return newError("is_sametype requires 2 arguments, got=%d", len(args))
			}

			return &object.Boolean{Value: args[0].Type() == args[1].Type()}
		},
	},
	"ord": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) != 1 {
				return newError("ord requires exactly 1 argument, got=%d", len(args))
			}
			str, ok := args[0].(*object.String)
			if !ok {
				return newError("ord argument must be STRING, got=%s", args[0].Type())
			}
			if str.Len() != 1 {
				return newError("ord expects a single character string, got length %d", str.Len())
			}
			return object.NewInteger(int64([]rune(str.Value)[0]))
		},
	},
	"chr": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) != 1 {
				return newError("chr requires exactly 1 argument, got=%d", len(args))
			}
			num, ok := args[0].(*object.Integer)
			if !ok {
				return newError("chr argument must be INTEGER, got=%s", args[0].Type())
			}
			if num.Value < 0 || num.Value > 255 {
				return newError("chr argument must be in range 0-255, got=%d", num.Value)
			}
			return &object.String{Value: string(rune(num.Value))}
		},
	},
	"open": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) < 1 || len(args) > 2 {
				return newError("open requires 1 or 2 arguments: path, [mode]")
			}

			// Get path argument
			pathStr, ok := extractStringBuiltin(args[0])
			if !ok {
				return newError("open path must be STRING, got=%s", args[0].Type())
			}

			// Get mode argument (default to "r")
			mode := "r"
			if len(args) == 2 {
				modeStr, ok := extractStringBuiltin(args[1])
				if !ok {
					return newError("open mode must be STRING, got=%s", args[1].Type())
				}
				mode = modeStr
			}

			// Validate mode
			if mode != "r" && mode != "w" && mode != "a" {
				return newError("invalid file mode: %s (must be 'r', 'w', or 'a')", mode)
			}

			// Get the File grimoire from stdlib environment
			if stdlibEnv == nil {
				return newError("stdlib not loaded")
			}

			fileGrimObj, exists := stdlibEnv.Get("File")
			if !exists {
				return newError("File grimoire not found in stdlib")
			}

			fileGrim, ok := fileGrimObj.(*object.Grimoire)
			if !ok {
				return newError("File is not a grimoire")
			}

			// Create a new File instance
			instance := object.NewInstance(fileGrim)

			// Set self reference
			instance.Env.Set("self", instance)

			// Initialize the File instance state
			instance.Env.Set("path", &object.String{Value: pathStr})
			instance.Env.Set("mode", &object.String{Value: mode})
			instance.Env.Set("encoding", &object.String{Value: "utf-8"})

			// Call fileOpen to get a real handle ID
			handleResult := modules.FileBuiltins["fileOpen"].Fn(
				&object.String{Value: pathStr},
				&object.String{Value: mode},
			)

			// Check for errors from fileOpen
			if errObj, isErr := handleResult.(*object.Error); isErr {
				return errObj
			}

			instance.Env.Set("handle", handleResult)
			instance.Env.Set("_closed", &object.Boolean{Value: false})

			return instance
		},
	},
	"parseHash": {
		Fn: func(args ...object.Object) object.Object {
			if len(args) != 1 {
				return newError("parseHash requires exactly 1 argument, got=%d", len(args))
			}

			// Extract string from argument
			hashStr, ok := extractStringBuiltin(args[0])
			if !ok {
				return newError("parseHash argument must be STRING, got=%s", args[0].Type())
			}

			// Parse as JSON (similar to httpParseJSON)
			var data any
			if err := json.Unmarshal([]byte(hashStr), &data); err != nil {
				// Return a more helpful error message
				return newError("parseHash: failed to parse string as JSON object: %s", err)
			}

			// Convert JSON data to Carrion object
			result := jsonToCarrionObject(data)

			// Ensure result is a hash
			if hash, ok := result.(*object.Hash); ok {
				return hash
			}

			return newError("parseHash: input must be a JSON object (dictionary/hashmap), got %s", result.Type())
		},
	},
}

// Add OS module functions to builtins when module is loaded
func init() {
	// Merge OS module functions into builtins
	maps.Copy(builtins, modules.OSBuiltins)
	// Merge File module functions into builtins
	maps.Copy(builtins, modules.FileBuiltins)
	// Merge Encoding module functions into builtins
	maps.Copy(builtins, modules.EncodingBuiltins)
	// Merge Sockets module functions into builtins
	maps.Copy(builtins, modules.SocketsModule)
	// Merge HTTP module functions into builtins
	maps.Copy(builtins, modules.HttpModule)
	// Merge Excel module functions into builtins
	maps.Copy(builtins, modules.ExcelBuiltins)
	// Merge Parser module functions into builtins
	maps.Copy(builtins, modules.ParserBuiltins)
}

// Global reference to the stdlib environment
var stdlibEnv *object.Environment

// SetStdlibEnv sets the global reference to the standard library environment
func SetStdlibEnv(env *object.Environment) {
	stdlibEnv = env
}

// wrapPrimitiveForBuiltin wraps a primitive object in a grimoire instance for use in builtin functions
// This creates String instances that support method calls like .lower()
func wrapPrimitiveForBuiltin(obj object.Object) object.Object {
	if stdlibEnv == nil {
		// Fallback: return primitive if no stdlib environment available
		return obj
	}

	var grimName string

	switch obj.Type() {
	case object.STRING_OBJ:
		grimName = "String"
	case object.INTEGER_OBJ:
		grimName = "Integer"
	case object.FLOAT_OBJ:
		grimName = "Float"
	case object.BOOLEAN_OBJ:
		grimName = "Boolean"
	default:
		return obj // Not a wrappable primitive, return as is
	}

	// Try to find the grimoire in the stdlib environment
	if grimObj, ok := stdlibEnv.Get(grimName); ok {
		if grimoire, isGrim := grimObj.(*object.Grimoire); isGrim {
			// Create instance exactly like the normal grimoire constructor
			instance := object.NewInstance(grimoire)

			// Set up the instance environment
			instance.Env.Set("self", instance)
			instance.Env.Set("value", obj)

			return instance
		}
	}

	// If grimoire not found, return the original object
	return obj
}

// extractIntegerValue extracts an integer value from various object types
func extractIntegerValue(obj object.Object) (int64, error) {
	switch v := obj.(type) {
	case *object.Integer:
		return v.Value, nil
	case *object.Instance:
		// Check if it's an Integer instance with a value
		if v.Grimoire.Name == "Integer" {
			if valueObj, exists := v.Env.Get("value"); exists {
				if intVal, ok := valueObj.(*object.Integer); ok {
					return intVal.Value, nil
				}
			}
		}
		return 0, fmt.Errorf("instance is not an Integer")
	case *object.Float:
		// Allow converting float to int
		return int64(v.Value), nil
	default:
		return 0, fmt.Errorf("cannot convert %s to integer", obj.Type())
	}
}

// jsonToCarrionObject converts JSON data to Carrion objects
func jsonToCarrionObject(data any) object.Object {
	switch v := data.(type) {
	case nil:
		return object.NONE
	case bool:
		if v {
			return &object.Boolean{Value: true}
		}
		return &object.Boolean{Value: false}
	case float64:
		// Check if it's an integer
		if v == float64(int64(v)) {
			return object.NewInteger(int64(v))
		}
		return &object.Float{Value: v}
	case string:
		return &object.String{Value: v}
	case []any:
		elements := make([]object.Object, len(v))
		for i, elem := range v {
			elements[i] = jsonToCarrionObject(elem)
		}
		return &object.Array{Elements: elements}
	case map[string]any:
		result := &object.Hash{
			Pairs: make(map[object.HashKey]object.HashPair),
		}
		for key, value := range v {
			keyObj := &object.String{Value: key}
			result.Set(keyObj.HashKey(), object.HashPair{
				Key:   keyObj,
				Value: jsonToCarrionObject(value),
			})
		}
		return result
	default:
		return &object.Error{Message: fmt.Sprintf("Unsupported JSON type: %T", v)}
	}
}

// GetBuiltins returns a copy of the built-ins map for external access
func GetBuiltins() map[string]*object.Builtin {
	result := make(map[string]*object.Builtin)
	maps.Copy(result, builtins)
	return result
}
