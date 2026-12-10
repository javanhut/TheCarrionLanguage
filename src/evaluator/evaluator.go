package evaluator

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/javanhut/TheCarrionLanguage/src/ast"
	"github.com/javanhut/TheCarrionLanguage/src/debug"
	"github.com/javanhut/TheCarrionLanguage/src/lexer"
	"github.com/javanhut/TheCarrionLanguage/src/object"
	"github.com/javanhut/TheCarrionLanguage/src/parser"
	"github.com/javanhut/TheCarrionLanguage/src/token"
)

var (
	NONE           = object.NONE
	TRUE           = &object.Boolean{Value: true}
	FALSE          = &object.Boolean{Value: false}
	importedFiles  = map[string]any{}
	MAX_CALL_DEPTH = 1000
)

// CallContext tracks function call state for better error reporting
type CallContext struct {
	FunctionName      string
	Node              ast.Node
	Parent            *CallContext
	env               *object.Environment
	depth             int
	IsDirectExecution bool             // True when file is run directly, false when imported
	MethodGrimoire    *object.Grimoire // The grimoire that owns the current method
	SourceFile        string           // The source file path being evaluated (for relative imports)
	callSite          bool             // pushed by a call expression: marks the caller's line, not a frame
}

// CleanupGlobalState clears all global state maps to prevent memory leaks
func CleanupGlobalState() {
	// Clear imported files
	importedFiles = make(map[string]any)

	// Cleanup goroutine manager
	CleanupGoroutineManager()
}

// CleanupGoroutineManager waits for goroutines to finish and resets the manager
func CleanupGoroutineManager() {

	// Create a channel to signal completion
	done := make(chan bool, 1)

	go func() {
		// Wait for all named goroutines to finish
		namedGoroutines := globalGoroutineManager.GetAllNamedGoroutines()
		for _, goroutine := range namedGoroutines {
			select {
			case <-goroutine.Done:
			case <-time.After(100 * time.Millisecond):
			}
		}

		// Wait for all anonymous goroutines to finish
		anonymousGoroutines := globalGoroutineManager.GetAllAnonymousGoroutines()
		for _, goroutine := range anonymousGoroutines {
			select {
			case <-goroutine.Done:
			case <-time.After(100 * time.Millisecond):
			}
		}

		done <- true
	}()

	// Wait for completion or timeout after 5 seconds
	select {
	case <-done:
		// All goroutines finished or timed out individually
	case <-time.After(5 * time.Second):
		// Global timeout reached
	}

	// Reset the global goroutine manager to a fresh state
	globalGoroutineManager.Reset()
}

func getSourcePosition(node ast.Node) object.SourcePosition {
	pos := object.SourcePosition{
		Filename: "unknown",
		Line:     0,
		Column:   0,
	}

	token := getNodeToken(node)
	if token != nil {
		pos.Line = token.Line
		pos.Column = token.Column
		if token.Filename != "" {
			pos.Filename = token.Filename
		}
	}

	return pos
}

func getNodeToken(node ast.Node) *token.Token {
	switch n := node.(type) {
	case *ast.Program:
		// For programs, try to get filename from the first statement
		var filename string
		if len(n.Statements) > 0 {
			if firstToken := getNodeToken(n.Statements[0]); firstToken != nil {
				filename = firstToken.Filename
			}
		}
		return &token.Token{
			Type:     token.NEWLINE,
			Literal:  "",
			Line:     1,
			Column:   1,
			Filename: filename,
		}
	case *ast.ExpressionStatement:
		return getNodeToken(n.Expression)
	case *ast.IntegerLiteral:
		return &n.Token
	case *ast.FloatLiteral:
		return &n.Token
	case *ast.StringLiteral:
		return &n.Token
	case *ast.Boolean:
		return &n.Token
	case *ast.Identifier:
		return &n.Token
	case *ast.PrefixExpression:
		return &n.Token
	case *ast.InfixExpression:
		return &n.Token
	case *ast.PostfixExpression:
		return &n.Token
	case *ast.IfStatement:
		return &n.Token
	case *ast.BlockStatement:
		return &n.Token
	case *ast.FunctionDefinition:
		return &n.Token
	case *ast.FunctionLiteral:
		return &n.Token
	case *ast.CallExpression:
		return &n.Token
	case *ast.ReturnStatement:
		return &n.Token
	case *ast.AssignStatement:
		return &n.Token
	case *ast.DotExpression:
		return &n.Token
	case *ast.IndexExpression:
		return &n.Token
	case *ast.ForStatement:
		return &n.Token
	case *ast.WhileStatement:
		return &n.Token
	case *ast.ArrayLiteral:
		return &n.Token
	case *ast.HashLiteral:
		return &n.Token
	case *ast.TupleLiteral:
		return &n.Token
	case *ast.MatchStatement:
		return &n.Token
	case *ast.GrimoireDefinition:
		return &n.Token
	case *ast.AttemptStatement:
		return &n.Token
	case *ast.WithStatement:
		return &n.Token
	case *ast.MainStatement:
		return &n.Token
	case *ast.RaiseStatement:
		return &n.Token
	case *ast.IgnoreStatement:
		return &n.Token
	case *ast.StopStatement:
		return &n.Token
	case *ast.SkipStatement:
		return &n.Token
	case *ast.DivergeStatement:
		return &n.Token
	case *ast.ConvergeStatement:
		return &n.Token
	case *ast.CheckStatement:
		return &n.Token
	case *ast.ElseStatement:
		return &n.Token
	case *ast.GlobalStatement:
		return &n.Token
	case *ast.SliceExpression:
		return &n.Token
	case *ast.WildcardExpression:
		return &n.Token
	case *ast.NamedArgument:
		return &n.Token
	default:
		// Return a synthetic token for unknown nodes to prevent nil pointer issues
		return &token.Token{
			Type:     token.ILLEGAL,
			Literal:  "unknown",
			Line:     1,
			Column:   1,
			Filename: "",
		}
	}
}

func newErrorWithTrace(
	format string,
	node ast.Node,
	ctx *CallContext,
	args ...any,
) object.Object {
	pos := getSourcePosition(node)
	message := fmt.Sprintf(format, args...)
	err := &object.ErrorWithTrace{
		ErrorType:     object.ERROR_OBJ,
		Message:       message,
		Position:      pos,
		CustomDetails: make(map[string]object.Object),
	}

	err.Stack = traceback(pos, ctx)
	return err
}

// newCustomErrorWithTrace creates a custom error with trace information
func newCustomErrorWithTrace(
	name string,
	message string,
	node ast.Node,
	ctx *CallContext,
	details map[string]object.Object,
) object.Object {
	pos := getSourcePosition(node)
	err := &object.ErrorWithTrace{
		ErrorType:     object.CUSTOM_ERROR_OBJ, // Use ErrorType instead of Type
		Message:       fmt.Sprintf("%s: %s", name, message),
		Position:      pos,
		CustomDetails: details,
	}

	if err.CustomDetails == nil {
		err.CustomDetails = make(map[string]object.Object)
	}
	// Message carries a "Name: " prefix for display; keep the raw text for e.message.
	err.CustomDetails["message"] = &object.String{Value: message}

	err.Stack = traceback(pos, ctx)
	return err
}

// newTypedError is newError for an error of a known class.
func newTypedError(class, format string, args ...any) object.Object {
	return &object.Error{Message: fmt.Sprintf(format, args...), Class: class}
}

func newError(format string, args ...any) object.Object {
	msg := fmt.Sprintf(format, args...)
	// Callers that know the source position use newErrorWithTrace; builtin
	// errors get their position where the builtin is called.
	return &object.Error{Message: msg}
}

func isPrimitiveLiteral(obj object.Object) bool {
	switch obj.Type() {
	case object.INTEGER_OBJ, object.FLOAT_OBJ, object.STRING_OBJ, object.BOOLEAN_OBJ:
		return true
	default:
		return false
	}
}

// wrapPrimitive defers wrapping — primitives stay as raw objects.
// Wrapping only happens on demand in evalDotExpression when a method is accessed.
func wrapPrimitive(obj object.Object, env *object.Environment, ctx *CallContext) object.Object {
	return obj
}

// wrapPrimitiveForMethod creates an Instance wrapping a primitive for method access.
// Called only from evalDotExpression when a method is actually invoked on a primitive.
func wrapPrimitiveForMethod(obj object.Object, env *object.Environment) object.Object {
	var grimName string

	switch obj.Type() {
	case object.INTEGER_OBJ:
		grimName = "Integer"
	case object.FLOAT_OBJ:
		grimName = "Float"
	case object.STRING_OBJ:
		grimName = "String"
	case object.BOOLEAN_OBJ:
		grimName = "Boolean"
	case object.ARRAY_OBJ:
		grimName = "Array"
	default:
		return obj
	}

	// Try stdlib environment first, then local
	var grimObj object.Object
	var ok bool
	if stdlibEnv != nil {
		grimObj, ok = stdlibEnv.Get(grimName)
	}
	if !ok {
		grimObj, ok = env.Get(grimName)
	}

	if ok {
		if grimoire, isGrim := grimObj.(*object.Grimoire); isGrim {
			instance := object.NewInstance(grimoire)
			instance.Env.Set("self", instance)

			if grimName == "Array" {
				if arrayObj, isArray := obj.(*object.Array); isArray {
					instance.Env.Set("elements", arrayObj)
				}
			} else {
				instance.Env.Set("value", obj)
			}

			return instance
		}
	}

	return obj
}

// unwrapPrimitive extracts the primitive value from a wrapped instance if applicable
func unwrapPrimitive(obj object.Object) object.Object {
	if instance, ok := obj.(*object.Instance); ok {
		// Check for primitive values wrapped in "value" field (String, Integer, Float, Boolean)
		if value, exists := instance.Env.Get("value"); exists {
			return value
		}
		// Check for Array instances which store data in "elements" field
		if instance.Grimoire.Name == "Array" {
			if elements, exists := instance.Env.Get("elements"); exists {
				// If elements is a direct Array, return it
				if arr, isArray := elements.(*object.Array); isArray {
					return arr
				}
				// If elements is another instance, try to unwrap it recursively
				if elemInstance, isInstance := elements.(*object.Instance); isInstance {
					if innerValue, innerExists := elemInstance.Env.Get("value"); innerExists {
						if arr, isArray := innerValue.(*object.Array); isArray {
							return arr
						}
					}
				}
			}
		}
	}
	return obj
}

// isBuiltinFunction checks if a function name is a builtin
func isBuiltinFunction(name string) bool {
	_, isBuiltin := builtins[name]
	return isBuiltin
}

// isGrimoireConstructor checks if a function name is a grimoire constructor
func isGrimoireConstructor(name string, env *object.Environment) bool {
	if obj, exists := env.Get(name); exists {
		_, isGrimoire := obj.(*object.Grimoire)
		return isGrimoire
	}
	return false
}

// shouldWrapStringResult determines if string results from a function should be wrapped in String grimoire instances
func shouldWrapStringResult(functionName string) bool {
	switch functionName {
	case "input", "fileRead", "osGetEnv", "osExpandEnv", "chr":
		return true
	default:
		return false
	}
}

// hasSelfInEnv checks if 'self' exists in the environment hierarchy
func hasSelfInEnv(env *object.Environment) bool {
	_, hasSelf := env.Get("self")
	return hasSelf
}

func isErrorWithTrace(obj object.Object) bool {
	_, ok := obj.(*object.ErrorWithTrace)
	return ok
}

// Main evaluation function
func Eval(node ast.Node, env *object.Environment, ctx *CallContext) object.Object {
	// Add nil parameter validation
	if node == nil {
		return &object.Error{Message: "cannot evaluate nil node"}
	}
	if env == nil {
		return newErrorWithTrace("environment cannot be nil", node, ctx)
	}
	// Add ctx validation
	if ctx == nil {
		ctx = &CallContext{
			FunctionName: "main", // top-level code, e.g. a REPL input
			Node:         node,
			Parent:       nil,
			env:          env,
		}
	}

	// Create a new call context if node is a function call
	if callExp, ok := node.(*ast.CallExpression); ok {
		funcName := "<anonymous function>"
		if ident, ok := callExp.Function.(*ast.Identifier); ok {
			funcName = ident.Value
		}

		newCtx := &CallContext{
			FunctionName:   funcName,
			Node:           node,
			Parent:         ctx,
			env:            env,
			MethodGrimoire: ctx.MethodGrimoire, // Inherit from parent
			callSite:       true,
		}
		ctx = newCtx
	}

	return evalNode(node, env, ctx)
}

// evalNode is the inner dispatch loop, separated to avoid defer overhead in Eval.
func evalNode(node ast.Node, env *object.Environment, ctx *CallContext) object.Object {
	switch node := node.(type) {
	case *ast.Program:
		return evalProgram(node, env, ctx)
	case *ast.ExpressionStatement:
		return Eval(node.Expression, env, ctx)
	case *ast.BlockStatement:
		return evalBlockStatement(node, env, ctx)
	case *ast.IfStatement:
		return evalIfExpression(node, env, ctx)
	case *ast.MainStatement:
		return evalBlockStatement(node.Body, env, ctx)

	case *ast.StopStatement:
		return object.STOP
	case *ast.SkipStatement:
		return object.SKIP
	case *ast.DivergeStatement:
		return evalDivergeStatement(node, env, ctx)
	case *ast.ConvergeStatement:
		return evalConvergeStatement(node, env, ctx)
	case *ast.CheckStatement:
		cond := Eval(node.Condition, env, ctx)
		if isError(cond) {
			return cond
		}

		// check(condition) and check(condition, "message") assert truthiness;
		// any other two-argument form, check(actual, expected), asserts equality.
		if node.Message != nil {
			second := Eval(node.Message, env, ctx)
			if isError(second) {
				return second
			}
			_, condIsBool := cond.(*object.Boolean)
			msg, secondIsString := second.(*object.String)
			if condIsBool && secondIsString {
				if !isTruthy(cond) {
					return assertionError(msg.Value, node, ctx, "expression", &object.String{Value: node.Condition.String()})
				}
				return object.NONE
			}
			if !valuesEqual(cond, second) {
				return assertionError(fmt.Sprintf("expected %s, got %s", object.Repr(second), object.Repr(cond)),
					node, ctx, "actual", cond, "expected", second)
			}
			return object.NONE
		}

		if !isTruthy(cond) {
			return assertionError(node.Condition.String(), node, ctx, "expression", &object.String{Value: node.Condition.String()})
		}
		return object.NONE

	case *ast.PrefixExpression:
		if node.Operator == "++" || node.Operator == "--" {
			return evalPrefixIncrementDecrement(node.Operator, node, env, ctx)
		}
		right := Eval(node.Right, env, ctx)
		if isError(right) {
			return right
		}
		return evalPrefixExpression(node.Operator, right, node, env, ctx)

	case *ast.InfixExpression:
		if compoundOperators[node.Operator] {
			return evalCompoundAssignment(node, env, ctx)
		}

		if node.Operator == "and" {
			left := Eval(node.Left, env, ctx)
			if isError(left) {
				return left
			}
			if !isTruthy(left) {
				return left
			}
			return Eval(node.Right, env, ctx)
		}

		if node.Operator == "or" {
			left := Eval(node.Left, env, ctx)
			if isError(left) {
				return left
			}
			if isTruthy(left) {
				return left
			}
			return Eval(node.Right, env, ctx)
		}

		left := Eval(node.Left, env, ctx)
		if isError(left) {
			if isErrorWithTrace(left) {
				return left
			}
			if errorObj, ok := left.(*object.Error); ok {
				return newErrorWithTrace("Error in left operand: %s", node, ctx, errorObj.Message)
			}
			return newErrorWithTrace("Error in left operand", node, ctx)
		}

		right := Eval(node.Right, env, ctx)
		if isError(right) {
			if isErrorWithTrace(right) {
				return right
			}
			if errorObj, ok := right.(*object.Error); ok {
				return newErrorWithTrace("Error in right operand: %s", node, ctx, errorObj.Message)
			}
			return newErrorWithTrace("Error in right operand", node, ctx)
		}

		result := evalInfixExpression(node.Operator, left, right, node, ctx, env)
		return result

	case *ast.PostfixExpression:
		return evalPostfixIncrementDecrement(node.Operator, node, env, ctx)

	case *ast.IntegerLiteral:
		primitive := object.NewInteger(node.Value)
		return wrapPrimitive(primitive, env, ctx)
	case *ast.FloatLiteral:
		primitive := &object.Float{Value: node.Value}
		return wrapPrimitive(primitive, env, ctx)
	case *ast.FStringLiteral:
		return evalFStringLiteral(node, env, ctx)
	case *ast.StringInterpolation:
		return evalStringInterpolation(node, env, ctx)
	case *ast.NoneLiteral:
		return object.NONE
	case *ast.WildcardExpression:
		return &object.String{Value: "_"}
	case *ast.ReturnStatement:
		var val object.Object = NONE
		if node.ReturnValue != nil {
			val = Eval(node.ReturnValue, env, ctx)
			if isError(val) {
				return val
			}
		}
		return &object.ReturnValue{Value: val}
	case *ast.Boolean:
		primitive := nativeBoolToBooleanObject(node.Value)
		return wrapPrimitive(primitive, env, ctx)
	case *ast.AssignStatement:
		return evalAssignStatement(node, env, ctx)
	case *ast.GlobalStatement:
		return evalGlobalStatement(node, env, ctx)
	case *ast.NonlocalStatement:
		for _, name := range node.Names {
			if !env.HasEnclosing(name.Value) {
				return newClassedError("NameError", "no binding for nonlocal '%s' found", node, ctx, name.Value)
			}
			env.MarkNonlocal(name.Value)
		}
		return NONE
	case *ast.ConditionalExpression:
		cond := Eval(node.Condition, env, ctx)
		if isError(cond) {
			return cond
		}
		if isTruthy(cond) {
			return Eval(node.Consequence, env, ctx)
		}
		return Eval(node.Alternative, env, ctx)
	case *ast.WhileStatement:
		return evalWhileStatement(node, env, ctx)
	case *ast.ForStatement:
		return evalForStatement(node, env, ctx)
	case *ast.ImportStatement:
		return evalImportStatement(node, env, ctx)
	case *ast.MatchStatement:
		return evalMatchStatement(node, env, ctx)
	case *ast.RaiseStatement:
		return evalRaiseStatement(node, env, ctx)
	case *ast.ArcaneGrimoire:
		return evalArcaneGrimoire(node, env, ctx)
	case *ast.Identifier:
		return evalIdentifier(node, env, ctx)
	case *ast.ArrayLiteral:
		elements := evalExpressions(node.Elements, env, ctx)
		if len(elements) == 1 && isError(elements[0]) {
			return elements[0]
		}

		// Return raw array — wrapping deferred to DotExpression on method access
		return &object.Array{Elements: elements}

	case *ast.StringLiteral:
		primitive := &object.String{Value: node.Value}
		return wrapPrimitive(primitive, env, ctx)
	case *ast.TupleLiteral:
		return evalTupleLiteral(node, env, ctx)
	case *ast.HashLiteral:
		return evalHashLiteral(node, env, ctx)
	case *ast.FunctionLiteral:
		return &object.Function{Parameters: node.Parameters, Body: node.Body, Env: env}
	case *ast.FunctionDefinition:
		fnObj := &object.Function{
			Parameters: node.Parameters,
			ReturnType: node.ReturnType,
			Body:       node.Body,
			Env:        env,
		}
		env.Set(node.Name.Value, fnObj)
		return fnObj
	case *ast.DotExpression:
		return evalDotExpression(node, env, ctx)
	case *ast.IndexExpression:
		left := Eval(node.Left, env, ctx)
		if isError(left) {
			return left
		}
		index := Eval(node.Index, env, ctx)
		if isError(index) {
			return index
		}
		return evalIndexExpression(left, index, node, ctx)
	case *ast.SliceExpression:
		left := Eval(node.Left, env, ctx)
		if isError(left) {
			return left
		}
		var start, end object.Object
		if node.Start != nil {
			start = Eval(node.Start, env, ctx)
			if isError(start) {
				return start
			}
		}
		if node.End != nil {
			end = Eval(node.End, env, ctx)
			if isError(end) {
				return end
			}
		}
		var step object.Object
		if node.Step != nil {
			step = Eval(node.Step, env, ctx)
			if isError(step) {
				return step
			}
		}
		return evalSliceExpression(left, start, end, step, node, ctx)
	case *ast.GrimoireDefinition:
		return evalGrimoireDefinition(node, env, ctx)
	case *ast.AttemptStatement:
		return evalAttemptStatement(node, env, ctx)
	case *ast.WithStatement:
		return evalWithStatement(node, env, ctx)
	case *ast.UnpackStatement:
		return evalUnpackStatement(node, env, ctx)
	case *ast.IgnoreStatement:
		return object.NONE
	case *ast.CallExpression:
		fnObj := Eval(node.Function, env, ctx)
		if isError(fnObj) {
			return fnObj
		}

		// Separate positional and named arguments
		positionalArgs := []object.Object{}
		namedArgs := make(map[string]object.Object)
		seenNamed := false

		for _, argExpr := range node.Arguments {
			if namedArg, isNamed := argExpr.(*ast.NamedArgument); isNamed {
				seenNamed = true
				val := Eval(namedArg.Value, env, ctx)
				if isError(val) {
					return val
				}
				// Check for duplicate keyword argument
				if _, exists := namedArgs[namedArg.Name.Value]; exists {
					return newClassedError("TypeError", "duplicate keyword argument: %s", node, ctx, namedArg.Name.Value)
				}
				namedArgs[namedArg.Name.Value] = val
			} else {
				if seenNamed {
					return newClassedError("TypeError", "positional argument follows keyword argument", node, ctx)
				}
				val := Eval(argExpr, env, ctx)
				if isError(val) {
					return val
				}
				positionalArgs = append(positionalArgs, val)
			}
		}

		return evalCallExpressionWithNamed(fnObj, positionalArgs, namedArgs, env, ctx, node)
	}

	return NONE
}

// EvalWithDebug evaluates an AST node with debug output
func EvalWithDebug(node ast.Node, env *object.Environment, ctx *CallContext, debugConfig *debug.Config) object.Object {
	// If no context provided, create one for direct execution
	if ctx == nil {
		ctx = &CallContext{
			FunctionName:      "main",
			Node:              node,
			Parent:            nil,
			env:               env,
			depth:             0,
			IsDirectExecution: true,
		}
	}

	if debugConfig == nil || !debugConfig.ShouldDebugEvaluator() {
		return Eval(node, env, ctx)
	}

	// Log the node being evaluated
	fmt.Fprintf(os.Stderr, "evaluator: Evaluating %T", node)
	if n, ok := node.(ast.Node); ok && n != nil {
		fmt.Fprintf(os.Stderr, " - %s", n.String())
	}
	fmt.Fprintf(os.Stderr, "\n")

	// Evaluate the node
	result := Eval(node, env, ctx)

	// Log the result
	if result != nil {
		fmt.Fprintf(os.Stderr, "evaluator: Result: %s (type: %s)\n", result.Inspect(), result.Type())
	} else {
		fmt.Fprintf(os.Stderr, "evaluator: Result: nil\n")
	}

	return result
}

func promoteErrors(objs []object.Object) object.Object {
	for _, o := range objs {
		if isError(o) {
			return o
		}
	}
	return nil
}

func evalStringInterpolation(
	si *ast.StringInterpolation,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	var sb strings.Builder

	for _, part := range si.Parts {
		switch p := part.(type) {
		case *ast.StringText:
			sb.WriteString(p.Value)
		case *ast.StringExpr:
			val := Eval(p.Expr, env, ctx)
			if isError(val) {
				return val
			}

			// Format the value according to the format specifier
			formattedVal := formatValue(val, p)
			sb.WriteString(formattedVal)
		}
	}

	return &object.String{Value: sb.String()}
}

// Helper to format values according to specified format
func formatValue(val object.Object, exprPart *ast.StringExpr) string {
	var formatted string

	// Basic conversion to string
	switch obj := val.(type) {
	case *object.Integer:
		formatted = strconv.FormatInt(obj.Value, 10)
	case *object.Float:
		if exprPart.Precision > 0 {
			formatted = strconv.FormatFloat(obj.Value, 'f', exprPart.Precision, 64)
		} else {
			formatted = strconv.FormatFloat(obj.Value, 'f', -1, 64)
		}
	case *object.Boolean:
		formatted = strconv.FormatBool(obj.Value)
	case *object.String:
		formatted = obj.Value
	case *object.None:
		formatted = "None"
	default:
		formatted = val.Inspect()
	}

	// Apply width and alignment
	if exprPart.Width > 0 {
		fillChar := ' '
		if exprPart.FillChar != 0 {
			fillChar = rune(exprPart.FillChar)
		}

		padding := exprPart.Width - len(formatted)
		if padding <= 0 {
			return formatted // No padding needed
		}

		switch exprPart.Alignment {
		case '<': // Left align
			return formatted + strings.Repeat(string(fillChar), padding)
		case '>': // Right align
			return strings.Repeat(string(fillChar), padding) + formatted
		case '^': // Center align
			leftPad := padding / 2
			rightPad := padding - leftPad
			return strings.Repeat(
				string(fillChar),
				leftPad,
			) + formatted + strings.Repeat(
				string(fillChar),
				rightPad,
			)
		default: // Default to left align
			return formatted + strings.Repeat(string(fillChar), padding)
		}
	}

	return formatted
}

func evalFStringLiteral(
	fslit *ast.FStringLiteral,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	var sb strings.Builder

	for _, part := range fslit.Parts {
		switch p := part.(type) {
		case *ast.FStringText:
			sb.WriteString(p.Value)
		case *ast.FStringExpr:
			val := Eval(p.Expr, env, ctx)
			if isError(val) {
				return val
			}
			sb.WriteString(val.Inspect())
		}
	}

	return &object.String{Value: sb.String()}
}

func evalArcaneGrimoire(
	node *ast.ArcaneGrimoire,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	methods := make(map[string]*object.Function)

	for _, method := range node.Methods {
		methods[method.Name.Value] = &object.Function{
			Parameters: method.Parameters,
			Body:       method.Body,
			Env:        env,
		}
	}

	grimoire := &object.Grimoire{
		Name:     node.Name.Value,
		Methods:  methods,
		Env:      env,
		IsArcane: true,
	}

	env.Set(node.Name.Value, grimoire)
	return grimoire
}

func evalRaiseStatement(
	node *ast.RaiseStatement,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	errObj := Eval(node.Error, env, ctx)
	if isError(errObj) {
		return errObj
	}
	if ce, ok := errObj.(*object.CustomError); ok {
		details := map[string]object.Object{"errorType": &object.String{Value: ce.Name}}
		maps.Copy(details, ce.Details)
		return newCustomErrorWithTrace(ce.Name, ce.Message, node, ctx, details)
	}

	if instance, ok := errObj.(*object.Instance); ok {
		message := ""
		if msg, ok := instance.Env.Get("message"); ok {
			if msgStr, ok := msg.(*object.String); ok {
				message = msgStr.Value
			}
		}

		// Check for String wrapper instances
		if instance.Grimoire.Name == "String" {
			if value, ok := instance.Env.Get("value"); ok {
				if strVal, ok := value.(*object.String); ok {
					message = strVal.Value
				}
			}
		}

		details := make(map[string]object.Object)
		details["errorType"] = &object.String{Value: instance.Grimoire.Name}
		details["instance"] = instance

		return newCustomErrorWithTrace(instance.Grimoire.Name, message, node, ctx, details)
	}

	if str, ok := errObj.(*object.String); ok {
		details := make(map[string]object.Object)
		details["errorType"] = &object.String{Value: "String"}
		details["instance"] = str
		return newCustomErrorWithTrace("Error", str.Value, node, ctx, details)
	}

	return newClassedError("TypeError", "cannot raise non-error object: %s", node, ctx, getObjectTypeString(errObj))
}

func evalExpressions(
	exps []ast.Expression,
	env *object.Environment,
	ctx *CallContext,
) []object.Object {
	result := make([]object.Object, 0, len(exps))

	for _, e := range exps {
		if e == nil {
			return []object.Object{&object.Error{Message: "cannot evaluate nil expression"}}
		}
		evaluated := Eval(e, env, ctx)
		if isError(evaluated) {
			return []object.Object{evaluated}
		}
		result = append(result, evaluated)
	}

	return result
}

func evalAttemptStatement(
	node *ast.AttemptStatement,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	tryCtx := &CallContext{
		FunctionName:   "attempt",
		Node:           node.TryBlock,
		Parent:         ctx,
		env:            env,
		MethodGrimoire: ctx.MethodGrimoire,
	}
	result := Eval(node.TryBlock, env, tryCtx)

	if isError(result) {
		raised := result
		for _, clause := range node.EnsnareClauses {
			matched, bindName, err := ensnareMatches(clause, raised, env, ctx)
			if err != nil {
				result = err
				break
			}
			if !matched {
				continue
			}
			// The handler runs in the enclosing scope, like any other block:
			// assignments made while handling the error must survive it.
			if bindName != "" {
				env.SetWithGlobalCheck(bindName, &object.CaughtError{OriginalError: raised})
			}
			handlerCtx := &CallContext{
				FunctionName:   "ensnare",
				Node:           clause.Consequence,
				Parent:         ctx,
				env:            env,
				MethodGrimoire: ctx.MethodGrimoire,
			}
			result = Eval(clause.Consequence, env, handlerCtx)
			if result == nil {
				result = NONE
			}
			break
		}
	}

	if node.ResolveBlock != nil {
		resolveCtx := &CallContext{FunctionName: "resolve", Node: node.ResolveBlock, Parent: ctx, env: env}
		resolveResult := Eval(node.ResolveBlock, env, resolveCtx)
		if isError(resolveResult) {
			return resolveResult
		}
	}
	return result
}

// ensnareMatches decides whether clause handles err, and the name (if any)
// the caught error is bound to.
func ensnareMatches(clause *ast.EnsnareClause, err object.Object, env *object.Environment, ctx *CallContext) (bool, string, object.Object) {
	bind := ""
	if clause.Alias != nil {
		bind = clause.Alias.Value
	}
	if clause.Condition == nil {
		return true, bind, nil
	}
	if ident, ok := clause.Condition.(*ast.Identifier); ok {
		_, defined := env.Get(ident.Value)
		if _, isBuiltin := builtins[ident.Value]; !defined && !isBuiltin {
			// Legacy form `ensnare e:` binds the error to a lowercase name.
			if clause.Alias == nil && ident.Value != "" && unicode.IsLower(rune(ident.Value[0])) {
				return true, ident.Value, nil
			}
			return false, "", newClassedError("NameError", "unknown error type '%s' in ensnare", ident, ctx, ident.Value)
		}
	}
	cond := Eval(clause.Condition, env, ctx)
	if isError(cond) {
		return false, "", cond
	}
	return errorMatches(cond, err, env), bind, nil
}

// errorMatches reports whether err is an instance of the error class cond.
// A grimoire matches its subclasses; BaseError and Error match everything.
func errorMatches(cond, err object.Object, env *object.Environment) bool {
	name, grim := errorClass(err)
	switch c := cond.(type) {
	case *object.Grimoire:
		if c.Name == "BaseError" || c.Name == name {
			return true
		}
		if grim == nil {
			if v, ok := env.Get(name); ok {
				grim, _ = v.(*object.Grimoire)
			}
		}
		for g := grim; g != nil; g = g.Inherits {
			if g == c || g.Name == c.Name {
				return true
			}
		}
		return false
	case *object.Builtin:
		return c == builtins["Error"]
	case *object.CustomError:
		return c.Name == name
	case *object.String:
		return c.Value == name || strings.HasPrefix(errorMessage(err), c.Value)
	case *object.Tuple:
		for _, el := range c.Elements {
			if errorMatches(el, err, env) {
				return true
			}
		}
	}
	return false
}

// errorClass returns the class name of an error and, when it was raised from
// a grimoire instance, that grimoire.
func errorClass(err object.Object) (string, *object.Grimoire) {
	switch e := err.(type) {
	case *object.CaughtError:
		return errorClass(e.OriginalError)
	case *object.CustomError:
		if e.ErrorType != nil {
			return e.ErrorType.Name, e.ErrorType
		}
		if e.Instance != nil {
			return e.Instance.Grimoire.Name, e.Instance.Grimoire
		}
		return e.Name, nil
	case *object.ErrorWithTrace:
		if inst, ok := e.CustomDetails["instance"].(*object.Instance); ok {
			return inst.Grimoire.Name, inst.Grimoire
		}
		if t, ok := e.CustomDetails["errorType"].(*object.String); ok && t.Value != "String" {
			return t.Value, nil
		}
		return classifyRuntimeError(e.Message), nil
	case *object.Error:
		if e.Class != "" {
			return e.Class, nil
		}
		return classifyRuntimeError(e.Message), nil
	}
	return "RuntimeError", nil
}

func errorMessage(err object.Object) string {
	switch e := err.(type) {
	case *object.CaughtError:
		return errorMessage(e.OriginalError)
	case *object.CustomError:
		return e.Message
	case *object.ErrorWithTrace:
		return e.Message
	case *object.Error:
		return e.Message
	}
	return err.Inspect()
}

// classifyRuntimeError maps an error message to its error class. The
// interpreter's own errors carry their class (newClassedError); this is the
// fallback for errors returned by builtins, which have no node to tag.
func classifyRuntimeError(msg string) string {
	has := func(subs ...string) bool {
		for _, sub := range subs {
			if strings.Contains(msg, sub) {
				return true
			}
		}
		return false
	}
	switch {
	case has("division by zero", "modulo by zero"):
		return "ZeroDivisionError"
	case has("maximum recursion depth"):
		return "RecursionError"
	case has("integer overflow"):
		return "OverflowError"
	case has("Assertion"):
		return "AssertionError"
	case has("identifier not found", "undefined variable", "cannot modify '", "no binding for nonlocal"):
		return "NameError"
	case has("index out of", "index") && has("out of bounds", "out of range"):
		return "IndexError"
	case has("KeyError"):
		return "KeyError"
	case has("undefined property or method", "has no method", "has no property", "not found on"):
		return "AttributeError"
	case has("no such file or directory", "cannot find the"): // Unix, Windows
		return "FileNotFoundError"
	case has("permission denied", "Access is denied"):
		return "PermissionError"
	case has("file exists", "already exists"):
		return "FileExistsError"
	case has("is a directory", "not a directory", "directory not empty", "too many open files"):
		return "OSError"
	case has("cannot convert", "invalid literal", "could not convert"):
		return "ValueError"
	case has("unsupported operation", "unknown operator", "type mismatch", "not callable", "not iterable", "cannot compare",
		"unhashable", "argument", "must be", "expects", "requires"):
		return "TypeError"
	}
	return "RuntimeError"
}

func evalWithStatement(
	ws *ast.WithStatement,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	resource := Eval(ws.Expression, env, ctx)
	if isError(resource) {
		return resource
	}
	if ws.Variable != nil {
		env.SetWithGlobalCheck(ws.Variable.Value, resource)
	}
	withCtx := &CallContext{FunctionName: "autoclose", Node: ws.Body, Parent: ctx, env: env}
	if lk, ok := resource.(*object.Lock); ok {
		lk.Acquire(-1) // autoclose lock: holds the lock for the block
		defer lk.Release()
	}
	result := Eval(ws.Body, env, withCtx)

	// close() runs however the body ended: normally, by return, or by error.
	if inst, ok := resource.(*object.Instance); ok {
		if closeFn, ok := inst.Grimoire.Methods["close"]; ok {
			closed := callMethod(inst, closeFn, "close", nil, nil, ws, ctx)
			if isError(closed) && !isError(result) {
				return closed
			}
		}
	}
	return result
}

func evalMatchStatement(
	ms *ast.MatchStatement,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	matchValue := Eval(ms.MatchValue, env, ctx)
	if isError(matchValue) {
		return matchValue
	}

	for _, caseClause := range ms.Cases {
		caseCondition := Eval(caseClause.Condition, env, ctx)
		if isError(caseCondition) {
			return caseCondition
		}

		if valuesEqual(matchValue, caseCondition) {
			caseCtx := &CallContext{
				FunctionName: "case",
				Node:         caseClause.Body,
				Parent:       ctx,
				env:          env,
			}
			return Eval(caseClause.Body, env, caseCtx)
		}
	}

	if ms.Default != nil {
		defaultCtx := &CallContext{
			FunctionName: "default_case",
			Node:         ms.Default.Body,
			Parent:       ctx,
			env:          env,
		}
		return Eval(ms.Default.Body, env, defaultCtx)
	}

	return NONE
}

func evalAssignStatement(
	node *ast.AssignStatement,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	// As in Python, the value is computed before any target is evaluated.
	val := Eval(node.Value, env, ctx)
	if isError(val) {
		return val
	}
	if err := assignTo(node.Name, val, node.TypeHint, node, env, ctx); err != nil {
		return err
	}
	return val
}

// typeHintsDeclared becomes true at the first annotated assignment (x: int = 1).
// Until then no variable can carry a hint, so assignments skip looking one up.
var typeHintsDeclared atomic.Bool

// assignTo binds val to an assignment or loop target: a name, an attribute,
// an index, or a (nested) tuple of targets, which unpacks any iterable.
// hint is the type hint of an annotated name, or nil. It returns an error or nil.
func assignTo(target ast.Expression, val object.Object, hint ast.Expression, node ast.Node, env *object.Environment, ctx *CallContext) object.Object {
	switch t := target.(type) {
	case *ast.Identifier:
		if t.Value == ".." { // discards the value
			return nil
		}
		// Check type hint if present
		if hint != nil {
			// Get the type name from the type hint expression
			typeHintIdent, ok := hint.(*ast.Identifier)
			if !ok {
				return newErrorWithTrace("invalid type hint: %s", node, ctx, hint.String())
			}
			expectedType := typeHintIdent.Value

			// Validate the type
			if !checkType(val, expectedType) {
				return newClassedError("TypeError", "type mismatch: cannot assign %s to variable '%s' with type hint %s", node, ctx, getObjectTypeString(val), t.Value, expectedType)
			}

			// Store the type hint for future validations
			typeHintKey := "__type_hint__" + t.Value
			env.Set(typeHintKey, &object.String{Value: expectedType})
			typeHintsDeclared.Store(true)
		} else if typeHintsDeclared.Load() {
			// Check if variable already has a type hint from previous assignment
			typeHintKey := "__type_hint__" + t.Value
			if existingTypeHint, exists := env.Get(typeHintKey); exists {
				if typeHintStr, ok := existingTypeHint.(*object.String); ok {
					if !checkType(val, typeHintStr.Value) {
						return newClassedError("TypeError", "type mismatch: cannot assign %s to variable '%s' with type hint %s", node, ctx, getObjectTypeString(val), t.Value, typeHintStr.Value)
					}
				}
			}
		}

		// Don't wrap primitives - this breaks arithmetic operations
		// Wrapping should only happen for explicit method calls on literals

		env.SetWithGlobalCheck(t.Value, val)
		return nil
	case *ast.DotExpression:
		left := Eval(t.Left, env, ctx)
		if isError(left) {
			return left
		}
		instance, ok := left.(*object.Instance)
		if !ok {
			return newClassedError("AttributeError", "cannot set attribute '%s' on %s", node, ctx, t.Right.Value, getObjectTypeString(left))
		}
		instance.Env.Set(t.Right.Value, val)
		return nil
	case *ast.IndexExpression:
		left := Eval(t.Left, env, ctx)
		if isError(left) {
			return left
		}
		index := Eval(t.Index, env, ctx)
		if isError(index) {
			return index
		}
		if res := evalIndexAssignment(left, index, val, node, ctx); isError(res) {
			return res
		}
		return nil
	case *ast.TupleLiteral:
		var values []object.Object
		if err := iterate(val, node, env, ctx, func(item object.Object) bool {
			values = append(values, item)
			return len(values) <= len(t.Elements) // one extra is enough to know there are too many
		}); err != nil {
			return err
		}
		if len(values) > len(t.Elements) {
			return newClassedError("ValueError", "too many values to unpack (expected %d)", node, ctx, len(t.Elements))
		}
		if len(values) < len(t.Elements) {
			return newClassedError("ValueError", "not enough values to unpack (expected %d, got %d)", node, ctx, len(t.Elements), len(values))
		}
		for i, el := range t.Elements {
			if err := assignTo(el, values[i], nil, node, env, ctx); err != nil {
				return err
			}
		}
		return nil
	}
	return newErrorWithTrace("cannot assign to %s", node, ctx, target.String())
}

func evalIndexAssignment(
	array, index, value object.Object,
	node ast.Node,
	ctx *CallContext,
) object.Object {
	switch array := array.(type) {
	case *object.Array:
		intIndex, ok := index.(*object.Integer)
		if !ok {
			return newClassedError("TypeError", "array index must be INTEGER, got %s", node, ctx, index.Type())
		}

		idx := intIndex.Value
		maxIndex := int64(len(array.Elements) - 1)

		// Handle negative indices Python-style
		if idx < 0 {
			idx = int64(len(array.Elements)) + idx
		}

		if idx < 0 || idx > maxIndex {
			if maxIndex < 0 {
				return newClassedError("IndexError", "index out of bounds: %d (array is empty)",
					node, ctx, idx)
			}
			return newClassedError("IndexError", "index out of bounds: %d (array length: %d, valid indices: 0-%d)",
				node, ctx, idx, maxIndex+1, maxIndex)
		}

		// Perform the assignment
		array.Elements[idx] = value
		return value

	case *object.Hash:
		// Unwrap primitives that may have been wrapped in Instance objects
		unwrappedIndex := unwrapPrimitive(index)
		key, ok := unwrappedIndex.(object.Hashable)
		if !ok {
			return newClassedError("TypeError", "unusable as hash key: %s", node, ctx, unwrappedIndex.Type())
		}

		pair := object.HashPair{Key: unwrappedIndex, Value: value}
		array.Set(key.HashKey(), pair)
		return value

	case *object.Instance:
		// Unwrap Instance-wrapped arrays and hashes
		unwrapped := unwrapPrimitive(array)
		if unwrapped != array {
			return evalIndexAssignment(unwrapped, index, value, node, ctx)
		}
		return newClassedError("TypeError", "index assignment not supported: %s", node, ctx, array.Type())

	default:
		return newClassedError("TypeError", "index assignment not supported: %s", node, ctx, array.Type())
	}
}

func checkType(val object.Object, expectedType string) bool {
	switch expectedType {
	case "str":
		// Check both primitive STRING and String grimoire instances
		if val.Type() == object.STRING_OBJ {
			return true
		}
		if instance, ok := val.(*object.Instance); ok && instance.Grimoire.Name == "String" {
			return true
		}
		return false
	case "int":
		// Check both primitive INTEGER and Integer grimoire instances
		if val.Type() == object.INTEGER_OBJ {
			return true
		}
		if instance, ok := val.(*object.Instance); ok && instance.Grimoire.Name == "Integer" {
			return true
		}
		return false
	case "float":
		// Check both primitive FLOAT and Float grimoire instances
		if val.Type() == object.FLOAT_OBJ {
			return true
		}
		if instance, ok := val.(*object.Instance); ok && instance.Grimoire.Name == "Float" {
			return true
		}
		return false
	case "bool":
		// Check both primitive BOOLEAN and Boolean grimoire instances
		if val.Type() == object.BOOLEAN_OBJ {
			return true
		}
		if instance, ok := val.(*object.Instance); ok && instance.Grimoire.Name == "Boolean" {
			return true
		}
		return false
	case "list":
		return val.Type() == object.ARRAY_OBJ
	case "dict":
		return val.Type() == object.MAP_OBJ
	case "None":
		return val.Type() == object.NONE_OBJ
	case "any":
		return true
	default:
		// For custom grimoire types, check if the value is an instance of that type
		if instance, ok := val.(*object.Instance); ok {
			return instance.Grimoire.Name == expectedType
		}
		return true
	}
}

func getGlobalEnv(env *object.Environment, ctx *CallContext) *object.Environment {
	for env.GetOuter() != nil {
		env = env.GetOuter()
	}
	return env
}

func evalGrimoireDefinition(
	node *ast.GrimoireDefinition,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	methods := map[string]*object.Function{}

	var parentGrimoire *object.Grimoire
	if node.Inherits != nil {
		parentObj, ok := env.Get(node.Inherits.Value)
		if !ok {
			return newErrorWithTrace(
				"parent grimoire '%s' not found",
				node,
				ctx,
				node.Inherits.Value,
			)
		}
		parentGrimoire, ok = parentObj.(*object.Grimoire)
		if !ok {
			return newClassedError("TypeError", "'%s' is not a grimoire", node, ctx, node.Inherits.Value)
		}

		maps.Copy(methods, parentGrimoire.Methods)
	}

	for _, method := range node.Methods {
		fn := &object.Function{
			Parameters: method.Parameters,
			Body:       method.Body,
			Env:        env,
		}
		if strings.HasPrefix(method.Name.Value, "__") {
			fn.IsPrivate = true
		} else if strings.HasPrefix(method.Name.Value, "_") {
			fn.IsProtected = true
		}

		if method.Token.Type == token.ARCANESPELL {
			fn.IsAbstract = true
		}
		methods[method.Name.Value] = fn
	}

	if parentGrimoire != nil {
		for name, method := range parentGrimoire.Methods {
			if method.IsAbstract {
				if _, ok := methods[name]; !ok {
					return newErrorWithTrace(
						"grimoire '%s' must implement abstract method '%s'",
						node, ctx, node.Name.Value, name)
				}
			}
		}
	}

	grimoire := &object.Grimoire{
		Name:       node.Name.Value,
		Methods:    methods,
		InitMethod: nil,
		Env:        env,
		Inherits:   parentGrimoire,
		IsArcane:   false,
	}

	if node.Token.Type == token.ARCANE {
		grimoire.IsArcane = true
	}
	if node.InitMethod != nil {
		grimoire.InitMethod = &object.Function{
			Parameters: node.InitMethod.Parameters,
			Body:       node.InitMethod.Body,
			Env:        env,
		}
	} else if parentGrimoire != nil {
		grimoire.InitMethod = parentGrimoire.InitMethod // init is inherited like any method
	}

	env.Set(node.Name.Value, grimoire)
	return grimoire
}

// evalStaticMethodCall executes a static method call on a grimoire
// Sets MethodGrimoire to the grimoire itself since static methods belong to the class
func evalStaticMethodCall(
	grimoire *object.Grimoire,
	methodName string,
	args []object.Object,
	named map[string]object.Object,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	method, ok := grimoire.Methods[methodName]
	if !ok {
		// Get available methods and find similar names for suggestions
		availableMethods := object.GetObjectMethods(grimoire)
		similarNames := object.FindSimilarNames(methodName, availableMethods, 3)

		if len(similarNames) > 0 {
			return newClassedError("AttributeError", "static method '%s' not found on %s. Did you mean '%s'?",
				ctx.Node, ctx, methodName, grimoire.Name, similarNames[0])
		}
		return newClassedError("AttributeError", "static method '%s' not found on %s",
			ctx.Node, ctx, methodName, grimoire.Name)
	}

	if method.IsPrivate && !sameClass(env, grimoire) {
		return newClassedError("AttributeError", "private static method '%s' not accessible outside its defining class",
			ctx.Node, ctx, methodName)
	}

	if method.IsProtected && !sameOrSubclass(env, grimoire) {
		return newClassedError("AttributeError", "protected static method '%s' not accessible here",
			ctx.Node, ctx, methodName)
	}

	// Create isolated method environment (no instance, no self)
	methodEnv := object.NewEnclosedEnvironment(grimoire.Env)

	// Add the grimoire constructor to the environment for self-instantiation
	methodEnv.Set(grimoire.Name, grimoire)

	// Create method context
	methodCtx := &CallContext{
		FunctionName:   grimoire.Name + "." + methodName,
		Node:           ctx.Node,
		Parent:         ctx,
		env:            methodEnv,
		MethodGrimoire: grimoire,
	}

	if err := bindArguments(method, methodEnv, args, named, false, methodCtx.FunctionName, ctx.Node, ctx); err != nil {
		return err
	}

	// Execute with bounds checking for recursive calls
	return evalWithRecursionLimit(method.Body, methodEnv, method, methodCtx, 0)
}

// bindMethodParameters binds arguments to method parameters, handling default values and self parameter
func wrapArrayInstance(arrayGrim *object.Grimoire, arr *object.Array) object.Object {
	if arrayGrim == nil {
		return arr
	}
	inst := object.NewInstance(arrayGrim)
	inst.Env.Set("self", inst)
	inst.Env.Set("elements", arr)
	return inst
}

// evalGrimoireMethodCall executes a method call on a grimoire instance
// Sets MethodGrimoire to the method's defining class for proper super resolution
// nativeArrayMethod handles performance-critical Array methods in Go instead of
// interpreting them in Carrion. Returns (result, true) if handled, (nil, false) otherwise.
func nativeArrayMethod(instance *object.Instance, methodName string, args []object.Object, ctx *CallContext) (object.Object, bool) {
	if instance.Grimoire.Name != "Array" {
		return nil, false
	}

	elemObj, exists := instance.Env.Get("elements")
	if !exists {
		return nil, false
	}
	arr, isArray := elemObj.(*object.Array)
	if !isArray {
		return nil, false
	}

	switch methodName {
	case "set":
		if len(args) != 2 {
			return nil, false
		}
		idxObj := unwrapPrimitive(args[0])
		intIdx, ok := idxObj.(*object.Integer)
		if !ok {
			return nil, false
		}
		idx := intIdx.Value
		if idx < 0 {
			idx = int64(len(arr.Elements)) + idx
		}
		if idx >= 0 && idx < int64(len(arr.Elements)) {
			arr.Elements[idx] = args[1]
		}
		return NONE, true

	case "get":
		if len(args) != 1 {
			return nil, false
		}
		idxObj := unwrapPrimitive(args[0])
		intIdx, ok := idxObj.(*object.Integer)
		if !ok {
			return nil, false
		}
		idx := intIdx.Value
		if idx < 0 {
			idx = int64(len(arr.Elements)) + idx
		}
		if idx < 0 || idx >= int64(len(arr.Elements)) {
			return NONE, true
		}
		return arr.Elements[idx], true

	case "append":
		if len(args) != 1 {
			return nil, false
		}
		arr.Elements = append(arr.Elements, args[0])
		return NONE, true

	case "pop":
		if len(arr.Elements) == 0 {
			return NONE, true
		}
		last := arr.Elements[len(arr.Elements)-1]
		arr.Elements = arr.Elements[:len(arr.Elements)-1]
		return last, true

	case "length":
		return object.NewInteger(int64(len(arr.Elements))), true

	case "is_empty":
		return nativeBoolToBooleanObject(len(arr.Elements) == 0), true

	case "first":
		if len(arr.Elements) == 0 {
			return NONE, true
		}
		return arr.Elements[0], true

	case "last":
		if len(arr.Elements) == 0 {
			return NONE, true
		}
		return arr.Elements[len(arr.Elements)-1], true

	case "clear":
		arr.Elements = arr.Elements[:0]
		return NONE, true

	case "reverse":
		n := len(arr.Elements)
		result := make([]object.Object, n)
		for i := range n {
			result[i] = arr.Elements[n-1-i]
		}
		return wrapArrayInstance(instance.Grimoire, &object.Array{Elements: result}), true

	case "sort":
		// Create a copy and sort it (non-mutating, matches Carrion semantics)
		sorted, err := sortedCopy(arr.Elements)
		if err != nil {
			return newErrorWithTrace("%s", ctx.Node, ctx, err.(*object.Error).Message), true
		}
		return wrapArrayInstance(instance.Grimoire, &object.Array{Elements: sorted}), true

	case "contains":
		if len(args) != 1 {
			return nil, false
		}
		target := args[0]
		for _, elem := range arr.Elements {
			if valuesEqual(elem, target) {
				return TRUE, true
			}
		}
		return FALSE, true

	case "index_of":
		if len(args) != 1 {
			return nil, false
		}
		target := args[0]
		for i, elem := range arr.Elements {
			if valuesEqual(elem, target) {
				return object.NewInteger(int64(i)), true
			}
		}
		return object.NewInteger(-1), true

	case "remove":
		if len(args) != 1 {
			return nil, false
		}
		target := args[0]
		found := false
		newElements := make([]object.Object, 0, len(arr.Elements))
		for _, elem := range arr.Elements {
			if !found && valuesEqual(elem, target) {
				found = true
				continue
			}
			newElements = append(newElements, elem)
		}
		arr.Elements = newElements
		return nativeBoolToBooleanObject(found), true

	case "slice":
		if len(args) != 2 {
			return nil, false
		}
		startObj := unwrapPrimitive(args[0])
		endObj := unwrapPrimitive(args[1])
		startInt, ok1 := startObj.(*object.Integer)
		endInt, ok2 := endObj.(*object.Integer)
		if !ok1 || !ok2 {
			return nil, false
		}
		start := startInt.Value
		end := endInt.Value
		n := int64(len(arr.Elements))
		if start < 0 {
			start = n + start
		}
		if end < 0 {
			end = n + end
		}
		result := make([]object.Object, 0)
		for i := start; i < end; i++ {
			if i >= 0 && i < n {
				result = append(result, arr.Elements[i])
			}
		}
		return &object.Array{Elements: result}, true
	}

	return nil, false
}

// objectLess compares two objects for sort ordering (less-than).
// orderOf is the language's single ordering: numbers by value (integers
// exactly), strings lexically. ok is false when a and b have no order.
func orderOf(a, b object.Object) (int, bool) {
	a, b = unwrapPrimitive(a), unwrapPrimitive(b)
	if x, ok := a.(*object.Integer); ok {
		if y, ok := b.(*object.Integer); ok {
			return cmp.Compare(x.Value, y.Value), true
		}
	}
	if isNumeric(a) && isNumeric(b) {
		return cmp.Compare(toFloat(a), toFloat(b)), true
	}
	if x, ok := a.(*object.String); ok {
		if y, ok := b.(*object.String); ok {
			return strings.Compare(x.Value, y.Value), true
		}
	}
	return 0, false
}

// sortedCopy returns items stably sorted, or an error naming the first pair
// of values that cannot be compared.
func sortedCopy(items []object.Object) ([]object.Object, object.Object) {
	out := slices.Clone(items)
	var bad object.Object
	slices.SortStableFunc(out, func(a, b object.Object) int {
		c, ok := orderOf(a, b)
		if !ok && bad == nil {
			bad = newTypedError("TypeError", "cannot compare %s and %s", getObjectTypeString(a), getObjectTypeString(b))
		}
		return c
	})
	if bad != nil {
		return nil, bad
	}
	return out, nil
}

// iterableItems materializes anything a for loop accepts, except iterator
// instances, as a slice.
func iterableItems(v object.Object) ([]object.Object, bool) {
	switch c := unwrapPrimitive(v).(type) {
	case *object.Range:
		// ponytail: list(range(10**12)) still tries to build it all, as Python does.
		out := make([]object.Object, c.Len())
		for i := range out {
			out[i] = object.NewInteger(c.At(int64(i)))
		}
		return out, true
	case *object.Array:
		return c.Elements, true
	case *object.Tuple:
		return c.Elements, true
	case *object.String:
		out := make([]object.Object, 0, len(c.Value))
		for _, r := range c.Value {
			out = append(out, &object.String{Value: string(r)})
		}
		return out, true
	case *object.Hash:
		pairs := c.OrderedPairs()
		out := make([]object.Object, len(pairs))
		for i, p := range pairs {
			out[i] = p.Key
		}
		return out, true
	}
	return nil, false
}

// extremum implements min and max: one iterable argument, or several values.
func extremum(name string, want int, args []object.Object) object.Object {
	items := args
	if len(args) == 1 {
		var ok bool
		if items, ok = iterableItems(args[0]); !ok {
			return newTypedError("TypeError", "'%s' object is not iterable", getObjectTypeString(args[0]))
		}
	}
	if len(items) == 0 {
		return newTypedError("ValueError", "%s() arg is an empty sequence", name)
	}
	best := items[0]
	for _, item := range items[1:] {
		c, ok := orderOf(item, best)
		if !ok {
			return newTypedError("TypeError", "cannot compare %s and %s", getObjectTypeString(item), getObjectTypeString(best))
		}
		if c == want {
			best = item
		}
	}
	return best
}

func evalGrimoireMethodCall(
	instance *object.Instance,
	methodName string,
	args []object.Object,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	// Fast path: native Go implementation for Array methods
	if result, handled := nativeArrayMethod(instance, methodName, args, ctx); handled {
		return result
	}

	method, ok := instance.Grimoire.Methods[methodName]
	if !ok {
		// Get available methods and find similar names for suggestions
		availableMethods := object.GetObjectMethods(instance)
		similarNames := object.FindSimilarNames(methodName, availableMethods, 3)

		if len(similarNames) > 0 {
			return newClassedError("AttributeError", "method '%s' not found on %s. Did you mean '%s'?",
				ctx.Node, ctx, methodName, instance.Grimoire.Name, similarNames[0])
		}
		return newClassedError("AttributeError", "method '%s' not found on %s",
			ctx.Node, ctx, methodName, instance.Grimoire.Name)
	}

	if method.IsPrivate && !sameClass(env, instance.Grimoire) {
		return newClassedError("AttributeError", "private method '%s' not accessible outside its defining class",
			ctx.Node, ctx, methodName)
	}

	if method.IsProtected && !sameOrSubclass(env, instance.Grimoire) {
		return newClassedError("AttributeError", "protected method '%s' not accessible here",
			ctx.Node, ctx, methodName)
	}

	return callMethod(instance, method, methodName, args, nil, ctx.Node, ctx)
}

// callMethod runs a grimoire method on an instance. Every method call path
// (obj.m(), bound methods, the iterator protocol) goes through here, so a
// method body always sees the same scope: its definition environment plus self.
func callMethod(
	instance *object.Instance,
	method *object.Function,
	name string,
	pos []object.Object,
	named map[string]object.Object,
	node ast.Node,
	ctx *CallContext,
) object.Object {
	if len(named) == 0 {
		if result, handled := nativeArrayMethod(instance, name, pos, ctx); handled {
			return result
		}
	}
	methodEnv := object.NewEnclosedEnvironment(method.Env)
	methodEnv.Set("self", instance)
	owner := findMethodOwner(instance, name, method)
	methodCtx := &CallContext{
		FunctionName:   owner.Name + "." + name,
		Node:           ctx.Node,
		Parent:         ctx,
		env:            methodEnv,
		MethodGrimoire: owner,
	}
	if err := bindArguments(method, methodEnv, pos, named, true, methodCtx.FunctionName, node, ctx); err != nil {
		return err
	}
	return evalWithRecursionLimit(method.Body, methodEnv, method, methodCtx, 0)
}

// findMethodOwner finds which grimoire in the inheritance chain owns the given method
// This is crucial for proper super resolution in multi-level inheritance, ensuring
// that super calls resolve to the parent of the method's defining class, not the instance's class
func findMethodOwner(instance *object.Instance, methodName string, method *object.Function) *object.Grimoire {
	current := instance.Grimoire
	for current != nil {
		// Check if this grimoire has the method
		if methodName == "init" {
			if current.InitMethod == method {
				return current
			}
		} else {
			if m, exists := current.Methods[methodName]; exists && m == method {
				return current
			}
		}
		current = current.Inherits
	}
	// Fallback: return the instance's grimoire if we can't find the owner
	return instance.Grimoire
}

func evalWithRecursionLimit(
	body *ast.BlockStatement,
	env *object.Environment,
	method *object.Function,
	ctx *CallContext,
	_ int,
) object.Object {
	ctx.depth = frameDepth(ctx.Parent) + 1
	if ctx.depth > MAX_CALL_DEPTH {
		return newClassedError("RecursionError", "maximum recursion depth exceeded (limit: %d)",
			body, ctx, MAX_CALL_DEPTH)
	}
	return unwrapReturnValue(Eval(body, env, ctx))
}

// frameDepth is the call depth of the nearest enclosing function frame.
// Depth lives on the context chain, which each goroutine owns, so no
// shared state is touched.
func frameDepth(ctx *CallContext) int {
	for c := ctx; c != nil; c = c.Parent {
		if c.depth > 0 {
			return c.depth
		}
	}
	return 0
}

// evalCallExpression calls fn with positional arguments only.
func evalCallExpression(
	fn object.Object,
	args []object.Object,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	return evalCallExpressionWithNamed(fn, args, nil, env, ctx, ctx.Node)
}

// evalCallExpressionWithNamed is the single entry point for calling anything.
func evalCallExpressionWithNamed(
	fn object.Object,
	pos []object.Object,
	named map[string]object.Object,
	env *object.Environment,
	ctx *CallContext,
	node ast.Node,
) object.Object {
	if isError(fn) {
		return fn
	}
	for _, a := range pos {
		if isError(a) {
			return a
		}
	}

	switch f := fn.(type) {
	case *object.Function:
		depth := frameDepth(ctx) + 1
		if depth > MAX_CALL_DEPTH {
			return newClassedError("RecursionError", "maximum recursion depth exceeded (%d)", ctx.Node, ctx, MAX_CALL_DEPTH)
		}
		name := ctx.FunctionName
		if name == "" {
			name = "<anonymous>"
		}
		extended := object.NewEnclosedEnvironment(f.Env)
		if err := bindArguments(f, extended, pos, named, false, name, node, ctx); err != nil {
			return err
		}
		fnCtx := &CallContext{
			FunctionName: name,
			Node:         f.Body,
			Parent:       ctx,
			env:          extended,
			depth:        depth,
		}
		return unwrapReturnValue(Eval(f.Body, extended, fnCtx))

	case *object.BoundMethod:
		return callMethod(f.Instance, f.Method, f.Name, pos, named, node, ctx)

	case *object.StaticMethod:
		return evalStaticMethodCall(f.Grimoire, f.Name, pos, named, env, ctx)

	case *object.Grimoire:
		if f.IsArcane {
			return newClassedError("TypeError", "cannot instantiate arcane grimoire: %s", ctx.Node, ctx, f.Name)
		}
		instance := object.NewInstance(f)
		if f.InitMethod == nil {
			if len(pos) > 0 || len(named) > 0 {
				return newClassedError("TypeError", "%s() takes no arguments", ctx.Node, ctx, f.Name)
			}
			return instance
		}
		depth := frameDepth(ctx) + 1
		if depth > MAX_CALL_DEPTH {
			return newClassedError("RecursionError", "maximum recursion depth exceeded (%d)", ctx.Node, ctx, MAX_CALL_DEPTH)
		}
		extended := object.NewEnclosedEnvironment(f.InitMethod.Env)
		extended.Set("self", instance)
		if err := bindArguments(f.InitMethod, extended, pos, named, true, f.Name, node, ctx); err != nil {
			return err
		}
		initCtx := &CallContext{
			FunctionName:   f.Name + ".init",
			Node:           f.InitMethod.Body,
			Parent:         ctx,
			env:            extended,
			depth:          depth,
			MethodGrimoire: f,
		}
		if result := Eval(f.InitMethod.Body, extended, initCtx); isError(result) {
			return result
		}
		return instance

	case *object.Builtin:
		if len(named) > 0 {
			return newClassedError("TypeError", "%s() does not accept keyword arguments", ctx.Node, ctx, ctx.FunctionName)
		}
		res := f.Fn(pos...)
		if err, ok := res.(*object.Error); ok {
			if err.Class != "" {
				return newClassedError(err.Class, "%s", ctx.Node, ctx, err.Message)
			}
			return newErrorWithTrace("%s", ctx.Node, ctx, err.Message)
		}
		return res

	default:
		return newClassedError("TypeError", "'%s' object is not callable", ctx.Node, ctx, getObjectTypeString(fn))
	}
}

// bindArguments binds a call's arguments into env. It is the only place the
// rules live: too many or too few arguments, unknown or duplicate keywords,
// defaults (always evaluated in the function's definition scope), *args, and
// parameter type hints.
func bindArguments(
	fn *object.Function,
	env *object.Environment,
	pos []object.Object,
	named map[string]object.Object,
	skipSelf bool,
	name string,
	node ast.Node,
	ctx *CallContext,
) object.Object {
	fail := func(format string, args ...any) object.Object {
		if ctx == nil || node == nil {
			return &object.Error{Message: fmt.Sprintf(format, args...)}
		}
		return newClassedError("TypeError", format, node, ctx, args...)
	}

	type paramSpec struct {
		name     string
		def      ast.Expression
		hint     ast.Expression
		variadic bool
	}
	var buf [8]paramSpec // on the stack: binding runs on every call
	specs := buf[:0]
	maxPositional := 0
	hasVariadic := false
	for _, pExpr := range fn.Parameters {
		var spec paramSpec
		switch p := pExpr.(type) {
		case *ast.Identifier:
			spec.name = p.Value
		case *ast.Parameter:
			spec = paramSpec{name: p.Name.Value, def: p.DefaultValue, hint: p.TypeHint, variadic: p.Variadic}
		default:
			continue
		}
		if skipSelf && spec.name == "self" {
			continue
		}
		specs = append(specs, spec)
		if spec.variadic {
			hasVariadic = true
			continue
		}
		if !hasVariadic {
			maxPositional++
		}
	}

	if len(named) > 0 {
		unknown := []string{}
		for k := range named {
			if !slices.ContainsFunc(specs, func(s paramSpec) bool { return s.name == k && !s.variadic }) {
				unknown = append(unknown, k)
			}
		}
		if len(unknown) > 0 {
			sort.Strings(unknown)
			return fail("%s() got an unexpected keyword argument '%s'", name, unknown[0])
		}
	}
	if !hasVariadic && len(pos) > maxPositional {
		return fail("%s() takes %d positional argument%s but %d %s given",
			name, maxPositional, plural(maxPositional), len(pos), wasWere(len(pos)))
	}

	posIdx := 0
	afterVariadic := false
	for _, p := range specs {
		if p.variadic {
			rest := make([]object.Object, len(pos)-posIdx)
			copy(rest, pos[posIdx:])
			env.Set(p.name, &object.Tuple{Elements: rest})
			posIdx = len(pos)
			afterVariadic = true
			continue
		}
		val, isNamed := named[p.name]
		provided := true
		switch {
		case !afterVariadic && posIdx < len(pos):
			if isNamed {
				return fail("%s() got multiple values for argument '%s'", name, p.name)
			}
			val = pos[posIdx]
			posIdx++
		case isNamed:
		case p.def != nil:
			val = Eval(p.def, fn.Env, ctx)
			if isError(val) {
				return val
			}
			provided = false
		default:
			return fail("%s() missing required argument '%s'", name, p.name)
		}
		if p.hint != nil {
			expected := getTypeString(p.hint)
			if provided && !isTypeCompatible(expected, getObjectTypeString(val)) {
				return fail("%s() argument '%s' expects %s but got %s",
					name, p.name, expected, getObjectTypeString(val))
			}
			env.Set("__type_hint__"+p.name, &object.String{Value: expected})
		}
		env.Set(p.name, val)
	}
	return nil
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func wasWere(n int) string {
	if n == 1 {
		return "was"
	}
	return "were"
}

func evalDotExpression(
	node *ast.DotExpression,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	// Note: Removed literal blocking code - primitives are now automatically wrapped
	leftObj := Eval(node.Left, env, ctx)
	if isError(leftObj) {
		return leftObj
	}

	// Handle super object access
	if superObj, ok := leftObj.(*object.Super); ok {
		var parentMethod *object.Function
		var methodExists bool

		// Check if it's the init method
		if node.Right.Value == "init" {
			parentMethod = superObj.Parent.InitMethod
			methodExists = (parentMethod != nil)
		} else {
			// Check regular methods
			parentMethod, methodExists = superObj.Parent.Methods[node.Right.Value]
		}

		if !methodExists {
			return newErrorWithTrace(
				"no method '%s' found in parent class",
				node,
				ctx,
				node.Right.Value,
			)
		}

		return &object.BoundMethod{
			Instance: superObj.Instance,
			Method:   parentMethod,
			Name:     node.Right.Value,
		}
	}

	// Handle super string-based access (fallback for original syntax)
	if node.Left.String() == "super" {
		instance, ok := env.Get("self")
		if !ok || instance == nil {
			return newErrorWithTrace("'super' can only be used in an instance method", node, ctx)
		}

		inst, ok := instance.(*object.Instance)
		if !ok {
			return newErrorWithTrace(
				"'super' must be used in an instance of a grimoire",
				node,
				ctx,
			)
		}

		if inst.Grimoire == nil || inst.Grimoire.Inherits == nil {
			return newErrorWithTrace("no parent class found for 'super'", node, ctx)
		}

		var parentMethod *object.Function
		var methodExists bool

		// Check if it's the init method
		if node.Right.Value == "init" {
			parentMethod = inst.Grimoire.Inherits.InitMethod
			methodExists = (parentMethod != nil)
		} else {
			// Check regular methods
			parentMethod, methodExists = inst.Grimoire.Inherits.Methods[node.Right.Value]
		}

		if !methodExists {
			return newErrorWithTrace(
				"no method '%s' found in parent class",
				node,
				ctx,
				node.Right.Value,
			)
		}

		return &object.BoundMethod{
			Instance: inst,
			Method:   parentMethod,
			Name:     node.Right.Value,
		}
	}

	// Handle namespace access (for import aliases)
	if namespace, ok := leftObj.(*object.Namespace); ok {
		fieldOrMethodName := node.Right.Value
		if val, found := namespace.Env.Get(fieldOrMethodName); found {
			return val
		}
		// Build suggestion context with namespace environment
		suggCtx := object.BuildSuggestionContext(nil, fieldOrMethodName, namespace.Env)
		suggestion := object.FormatSuggestion(suggCtx)
		if suggestion != "" {
			return newClassedError("AttributeError", "undefined member in namespace: %s. %s", node, ctx, fieldOrMethodName, suggestion)
		}
		return newClassedError("AttributeError", "undefined member in namespace: %s", node, ctx, fieldOrMethodName)
	}

	// Handle static method calls on grimoire classes
	if grimoire, ok := leftObj.(*object.Grimoire); ok {
		methodName := node.Right.Value
		method, exists := grimoire.Methods[methodName]
		if !exists {
			// Build suggestion context for helpful error message
			suggCtx := object.BuildSuggestionContext(grimoire, methodName, env)
			suggestion := object.FormatSuggestion(suggCtx)
			if suggestion != "" {
				return newClassedError("AttributeError", "undefined static method: %s. %s", node, ctx, methodName, suggestion)
			}
			return newClassedError("AttributeError", "undefined static method: %s", node, ctx, methodName)
		}

		// Return a static method wrapper that doesn't require self
		return &object.StaticMethod{
			Grimoire: grimoire,
			Method:   method,
			Name:     methodName,
		}
	}

	// Handle CaughtError access
	if caughtErr, ok := leftObj.(*object.CaughtError); ok {
		switch node.Right.Value {
		case "message":
			return &object.String{Value: caughtErr.GetMessage()}
		case "type":
			name, _ := errorClass(caughtErr.OriginalError)
			return &object.String{Value: name}
		default:
			return newClassedError("AttributeError", "CaughtError has no property: %s", node, ctx, node.Right.Value)
		}
	}

	if lk, ok := leftObj.(*object.Lock); ok {
		switch node.Right.Value {
		case "acquire": // acquire(blocking=True, timeout=-1), as in Python
			return &object.Builtin{Fn: func(args ...object.Object) object.Object {
				if len(args) > 2 {
					return newTypedError("TypeError", "acquire() takes at most 2 arguments (%d given)", len(args))
				}
				blocking, seconds := true, -1.0
				if len(args) > 0 {
					blocking = isTruthy(args[0])
				}
				if len(args) > 1 {
					switch t := unwrapPrimitive(args[1]).(type) {
					case *object.Integer:
						seconds = float64(t.Value)
					case *object.Float:
						seconds = t.Value
					default:
						return newTypedError("TypeError", "acquire() timeout must be a number, not '%s'", getObjectTypeString(args[1]))
					}
					if !blocking && seconds != -1 {
						return newTypedError("ValueError", "can't specify a timeout for a non-blocking call")
					}
					if seconds < 0 && seconds != -1 {
						return newTypedError("ValueError", "timeout value must be a non-negative number")
					}
				}
				wait := time.Duration(seconds * float64(time.Second))
				if !blocking {
					wait = 0
				}
				return nativeBoolToBooleanObject(lk.Acquire(wait))
			}}
		case "locked":
			return &object.Builtin{Fn: func(args ...object.Object) object.Object {
				return nativeBoolToBooleanObject(lk.Locked())
			}}
		case "release":
			return &object.Builtin{Fn: func(args ...object.Object) object.Object {
				if !lk.Release() {
					return newTypedError("RuntimeError", "release of unlocked Lock")
				}
				return NONE
			}}
		}
		return newClassedError("AttributeError", "Lock has no method '%s'", node, ctx, node.Right.Value)
	}

	if h, ok := leftObj.(*object.Hash); ok {
		if m := hashMethod(h, node.Right.Value); m != nil {
			return m
		}
		return newClassedError("AttributeError", "dict has no method '%s'", node, ctx, node.Right.Value)
	}

	// Wrap primitives on demand for method access (e.g., "hello".upper())
	switch leftObj.Type() {
	case object.INTEGER_OBJ, object.FLOAT_OBJ, object.STRING_OBJ, object.BOOLEAN_OBJ, object.ARRAY_OBJ:
		leftObj = wrapPrimitiveForMethod(leftObj, env)
	}

	instance, ok := leftObj.(*object.Instance)
	if !ok {
		return newClassedError("TypeError", "type error: %s is not an instance or namespace", node, ctx, getObjectTypeString(leftObj))
	}

	fieldOrMethodName := node.Right.Value

	if val, found := instance.Env.Get(fieldOrMethodName); found {
		return val
	}

	method, ok := instance.Grimoire.Methods[fieldOrMethodName]
	if !ok {
		// Build suggestion context for helpful error message
		suggCtx := object.BuildSuggestionContext(instance, fieldOrMethodName, env)
		suggestion := object.FormatSuggestion(suggCtx)
		if suggestion != "" {
			return newClassedError("AttributeError", "undefined property or method: %s. %s", node, ctx, fieldOrMethodName, suggestion)
		}
		return newClassedError("AttributeError", "undefined property or method: %s", node, ctx, fieldOrMethodName)
	}

	if method.IsPrivate && !sameClass(env, instance.Grimoire) {
		return newErrorWithTrace(
			"private method '%s' not accessible outside its defining class",
			node, ctx, fieldOrMethodName)
	}

	if method.IsProtected && !sameOrSubclass(env, instance.Grimoire) {
		return newClassedError("AttributeError", "protected method '%s' not accessible here",
			node, ctx, fieldOrMethodName)
	}

	return &object.BoundMethod{
		Instance: instance,
		Method:   method,
		Name:     fieldOrMethodName,
	}
}

// Helper function to check if a node is a literal
func isLiteralNode(node ast.Expression) bool {
	switch node.(type) {
	case *ast.IntegerLiteral, *ast.FloatLiteral, *ast.StringLiteral, *ast.Boolean:
		return true
	default:
		return false
	}
}

// Modify the unwrapReturnValue function to help with method chaining
func unwrapReturnValue(obj object.Object) object.Object {
	if returnValue, ok := obj.(*object.ReturnValue); ok {
		return returnValue.Value
	}
	return obj
}

func sameClass(env *object.Environment, target *object.Grimoire) bool {
	callerSelf, ok := env.Get("self")
	if !ok || callerSelf == nil {
		return false
	}
	callerInst, ok := callerSelf.(*object.Instance)
	if !ok || callerInst == nil {
		return false
	}
	return callerInst.Grimoire == target
}

func sameOrSubclass(env *object.Environment, target *object.Grimoire) bool {
	callerSelf, ok := env.Get("self")
	if !ok || callerSelf == nil {
		return false
	}
	callerInst, ok := callerSelf.(*object.Instance)
	if !ok || callerInst == nil {
		return false
	}

	sb := callerInst.Grimoire
	for sb != nil {
		if sb == target {
			return true
		}
		sb = sb.Inherits
	}
	return false
}

func evalHashLiteral(
	node *ast.HashLiteral,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	hash := object.NewHash()
	for _, keyNode := range node.Keys {
		key := Eval(keyNode, env, ctx)
		if isError(key) {
			return key
		}
		unwrappedKey := unwrapPrimitive(key)
		hashKey, ok := unwrappedKey.(object.Hashable)
		if !ok {
			return newClassedError("TypeError", "unusable as hash key: %s", node, ctx, unwrappedKey.Type())
		}
		value := Eval(node.Pairs[keyNode], env, ctx)
		if isError(value) {
			return value
		}
		hash.Set(hashKey.HashKey(), object.HashPair{Key: unwrappedKey, Value: value})
	}
	return hash
}

func evalTupleLiteral(
	tl *ast.TupleLiteral,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	elements := evalExpressions(tl.Elements, env, ctx)
	if len(elements) == 1 && isError(elements[0]) {
		return elements[0]
	}

	return &object.Tuple{Elements: elements}
}

func evalIndexExpression(left, index object.Object, node ast.Node, ctx *CallContext) object.Object {
	// Unwrap instances to get the underlying primitive values
	unwrappedLeft := unwrapPrimitive(left)
	unwrappedIndex := unwrapPrimitive(index)

	switch {
	case unwrappedLeft.Type() == object.RANGE_OBJ:
		r := unwrappedLeft.(*object.Range)
		i, ok := unwrappedIndex.(*object.Integer)
		if !ok {
			return newClassedError("TypeError", "range indices must be integers, not %s", node, ctx, getObjectTypeString(index))
		}
		n, k := r.Len(), i.Value
		if k < 0 {
			k += n
		}
		if k < 0 || k >= n {
			return newClassedError("IndexError", "range object index out of range", node, ctx)
		}
		return object.NewInteger(r.At(k))
	case unwrappedLeft.Type() == object.TUPLE_OBJ:
		return evalTupleIndexExpression(unwrappedLeft, unwrappedIndex, node, ctx)
	case unwrappedLeft.Type() == object.ARRAY_OBJ && unwrappedIndex.Type() == object.INTEGER_OBJ:
		return evalArrayIndexExpression(unwrappedLeft, unwrappedIndex, node, ctx)
	case unwrappedLeft.Type() == object.MAP_OBJ:
		return evalHashIndexExpression(unwrappedLeft, unwrappedIndex, node, ctx)
	case unwrappedLeft.Type() == object.STRING_OBJ && unwrappedIndex.Type() == object.INTEGER_OBJ:
		result := evalStringIndexExpression(unwrappedLeft, unwrappedIndex, node, ctx)
		// If the original left was an instance, wrap the result back to maintain consistency
		if left.Type() == object.INSTANCE_OBJ {
			// Get current environment - use a simple approach
			var currentEnv *object.Environment
			if ctx != nil && ctx.env != nil {
				currentEnv = ctx.env
			} else {
				// Create a temporary environment if none available
				currentEnv = object.NewEnvironment()
			}
			return wrapPrimitive(result, currentEnv, ctx)
		}
		return result
	case left.Type() == object.INSTANCE_OBJ:
		// Handle special case where instance might have custom indexing behavior
		if instance, ok := left.(*object.Instance); ok {
			// Check if the instance has a get method for custom indexing
			if _, exists := instance.Grimoire.Methods["get"]; exists {
				// Get current environment for method call
				var currentEnv *object.Environment
				if ctx != nil && ctx.env != nil {
					currentEnv = ctx.env
				} else {
					currentEnv = object.NewEnvironment()
				}
				return evalGrimoireMethodCall(instance, "get", []object.Object{index}, currentEnv, ctx)
			}
			// If no custom get method, fall back to unwrapped handling
			if unwrappedLeft.Type() == object.STRING_OBJ && unwrappedIndex.Type() == object.INTEGER_OBJ {
				result := evalStringIndexExpression(unwrappedLeft, unwrappedIndex, node, ctx)
				// Wrap result back since original was instance
				var currentEnv *object.Environment
				if ctx != nil && ctx.env != nil {
					currentEnv = ctx.env
				} else {
					currentEnv = object.NewEnvironment()
				}
				return wrapPrimitive(result, currentEnv, ctx)
			}
		}
		return newClassedError("TypeError", "invalid instance for indexing: %s", node, ctx, left.Type())
	default:
		return newClassedError("TypeError", "index operator not supported: %s", node, ctx, left.Type())
	}
}

func evalTupleIndexExpression(
	tuple, index object.Object,
	node ast.Node,
	ctx *CallContext,
) object.Object {
	tupleObj, ok := tuple.(*object.Tuple)
	if !ok {
		return newClassedError("TypeError", "not a tuple: %s", node, ctx, tuple.Type())
	}

	indexObj, ok := index.(*object.Integer)
	if !ok {
		return newClassedError("TypeError", "tuple index must be INTEGER, got %s", node, ctx, index.Type())
	}
	idx := int(indexObj.Value)

	// Handle negative indices
	if idx < 0 {
		idx = len(tupleObj.Elements) + idx
	}

	if idx < 0 || idx >= len(tupleObj.Elements) {
		tupleLen := len(tupleObj.Elements)
		if tupleLen == 0 {
			return newClassedError("IndexError", "index out of bounds: %d (tuple is empty)",
				node, ctx, idx)
		}
		return newClassedError("IndexError", "index out of bounds: %d (tuple length: %d, valid indices: 0-%d)",
			node, ctx, idx, tupleLen, tupleLen-1)
	}

	return tupleObj.Elements[idx]
}

func evalHashIndexExpression(
	hash, index object.Object,
	node ast.Node,
	ctx *CallContext,
) object.Object {
	hashObject, ok := hash.(*object.Hash)
	if !ok {
		return newClassedError("TypeError", "not a hash: %s", node, ctx, hash.Type())
	}
	// Unwrap primitives that may have been wrapped in Instance objects
	unwrappedIndex := unwrapPrimitive(index)
	key, ok := unwrappedIndex.(object.Hashable)
	if !ok {
		return newClassedError("TypeError", "unusable as hash key: %s", node, ctx, unwrappedIndex.Type())
	}
	pair, ok := hashObject.Pairs[key.HashKey()]
	if !ok {
		return newCustomErrorWithTrace("KeyError", object.Repr(unwrappedIndex), node, ctx,
			map[string]object.Object{"errorType": &object.String{Value: "KeyError"}})
	}
	return pair.Value
}

func evalArrayIndexExpression(
	array, index object.Object,
	node ast.Node,
	ctx *CallContext,
) object.Object {
	arrayObject, ok := array.(*object.Array)
	if !ok {
		return newClassedError("TypeError", "index operation not supported on %s", node, ctx, array.Type())
	}

	intIndex, ok := index.(*object.Integer)
	if !ok {
		return newClassedError("TypeError", "array index must be INTEGER, got %s", node, ctx, index.Type())
	}

	idx := intIndex.Value
	maxIndex := int64(len(arrayObject.Elements) - 1)

	// Handle negative indices like Python
	if idx < 0 {
		idx = int64(len(arrayObject.Elements)) + idx
	}

	if idx < 0 || idx > maxIndex {
		if maxIndex < 0 {
			return newClassedError("IndexError", "index out of bounds: %d (array is empty)",
				node, ctx, idx)
		}
		return newClassedError("IndexError", "index out of bounds: %d (array length: %d, valid indices: 0-%d)",
			node, ctx, idx, maxIndex+1, maxIndex)
	}

	return arrayObject.Elements[idx]
}

func evalStringIndexExpression(
	str, index object.Object,
	node ast.Node,
	ctx *CallContext,
) object.Object {
	stringObj, ok := str.(*object.String)
	if !ok {
		return newClassedError("TypeError", "index operation not supported on %s", node, ctx, str.Type())
	}

	intIndex, ok := index.(*object.Integer)
	if !ok {
		return newClassedError("TypeError", "string index must be INTEGER, got %s", node, ctx, index.Type())
	}

	strLen := int64(stringObj.Len())
	idx := intIndex.Value
	if idx < 0 {
		idx += strLen
	}
	if idx < 0 || idx >= strLen {
		return newClassedError("IndexError", "string index %d out of range (length %d)", node, ctx, intIndex.Value, strLen)
	}
	return &object.String{Value: stringObj.CharAt(int(idx))}
}

func evalIdentifier(node *ast.Identifier, env *object.Environment, ctx *CallContext) object.Object {
	// Handle super keyword
	if node.Value == "super" {
		instance, ok := env.Get("self")
		if !ok || instance == nil {
			return newErrorWithTrace("'super' can only be used in an instance method", node, ctx)
		}

		inst, ok := instance.(*object.Instance)
		if !ok {
			return newErrorWithTrace(
				"'super' must be used in an instance of a grimoire",
				node,
				ctx,
			)
		}

		// Use the method's grimoire context if available, otherwise fall back to instance grimoire
		// This ensures super resolves to the parent of the current method's class, not the instance's class
		// Critical for multi-level inheritance to work correctly
		var currentGrimoire *object.Grimoire
		if ctx.MethodGrimoire != nil {
			currentGrimoire = ctx.MethodGrimoire
		} else {
			currentGrimoire = inst.Grimoire
		}

		if currentGrimoire == nil || currentGrimoire.Inherits == nil {
			return newErrorWithTrace("no parent class found for 'super'", node, ctx)
		}

		// Return a super object that can be used for method calls
		return &object.Super{
			Instance: inst,
			Parent:   currentGrimoire.Inherits,
		}
	}

	// First check the environment for user-defined variables.
	if val, ok := env.Get(node.Value); ok {
		return val
	}
	// Then check builtins.
	if builtin, ok := builtins[node.Value]; ok {
		return builtin
	}
	if node.Value == "None" {
		return object.NONE
	}
	// Build suggestion context with current environment
	suggCtx := object.BuildSuggestionContext(nil, node.Value, env)
	suggestion := object.FormatSuggestion(suggCtx)
	if suggestion != "" {
		return newClassedError("NameError", "identifier not found: %s. %s", node, ctx, node.Value, suggestion)
	}
	return newClassedError("NameError", "identifier not found: %s", node, ctx, node.Value)
}

func evalProgram(program *ast.Program, env *object.Environment, ctx *CallContext) object.Object {
	var result object.Object
	var mainStatement *ast.MainStatement

	// Create a proper program context if none exists
	if ctx == nil {
		ctx = &CallContext{
			FunctionName:      "<program>",
			Node:              program,
			Parent:            nil,
			IsDirectExecution: true,
			env:               env,
		}
	}

	// First pass: check if main statement exists
	for _, statement := range program.Statements {
		if mainStmt, ok := statement.(*ast.MainStatement); ok {
			mainStatement = mainStmt
			break
		}
	}

	// Second pass: process statements based on whether main exists
	for _, statement := range program.Statements {
		if _, ok := statement.(*ast.MainStatement); ok {
			// Skip main statement for now
			continue
		}

		// If main exists, only execute function definitions, class definitions, and assignments
		// Skip other top-level executable statements
		if mainStatement != nil {
			if _, ok := statement.(*ast.FunctionDefinition); ok {
				// Execute function definitions
				result = Eval(statement, env, ctx)
			} else if _, ok := statement.(*ast.GrimoireDefinition); ok {
				// Execute class definitions
				result = Eval(statement, env, ctx)
			} else if _, ok := statement.(*ast.AssignStatement); ok {
				// Execute assignment statements
				result = Eval(statement, env, ctx)
			} else if exprStmt, ok := statement.(*ast.ExpressionStatement); ok {
				// Skip expression statements like print calls when main exists
				_ = exprStmt // Avoid unused variable warning
			} else {
				// Execute other statements (imports, etc.)
				result = Eval(statement, env, ctx)
			}
		} else {
			// No main block, execute everything normally (backward compatibility)
			result = Eval(statement, env, ctx)
		}

		switch result.(type) {
		case *object.ReturnValue:
			return result.(*object.ReturnValue).Value
		case *object.Error, *object.ErrorWithTrace:
			return result
		}
	}

	// If main statement exists, execute it last (only for direct execution)
	if mainStatement != nil && ctx != nil && ctx.IsDirectExecution {
		mainCtx := &CallContext{
			FunctionName:      "main",
			Node:              mainStatement,
			Parent:            ctx,
			IsDirectExecution: true,
			env:               env,
		}
		result = Eval(mainStatement, env, mainCtx)

		switch result.(type) {
		case *object.ReturnValue:
			return result.(*object.ReturnValue).Value
		case *object.Error, *object.ErrorWithTrace:
			return result
		}
	}

	return result
}

func evalBlockStatement(
	block *ast.BlockStatement,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	var result object.Object

	for _, statement := range block.Statements {
		result = Eval(statement, env, ctx)

		if result != nil {
			rt := result.Type()

			if rt == object.RETURN_VALUE_OBJ ||
				rt == object.ERROR_OBJ ||
				rt == object.CUSTOM_ERROR_OBJ ||
				rt == object.STOP.Type() ||
				rt == object.SKIP.Type() ||
				isErrorWithTrace(result) {
				return result
			}
		}
	}

	return result
}

func nativeBoolToBooleanObject(input bool) *object.Boolean {
	if input {
		return TRUE
	}
	return FALSE
}

func evalPrefixExpression(
	operator string,
	right object.Object,
	node *ast.PrefixExpression,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	switch operator {
	case "!", "not":
		return nativeBoolToBooleanObject(!isTruthy(right))
	case "~":
		intOperand, ok := unwrapPrimitive(right).(*object.Integer)
		if !ok {
			return newClassedError("TypeError", "unsupported operand type for ~: %s", node, ctx, right.Type())
		}
		return object.NewInteger(^intOperand.Value)
	case "-":
		switch v := unwrapPrimitive(right).(type) {
		case *object.Integer:
			if v.Value == math.MinInt64 {
				return newClassedError("OverflowError", "integer overflow: -(%d)", node, ctx, v.Value)
			}
			return object.NewInteger(-v.Value)
		case *object.Float:
			return &object.Float{Value: -v.Value}
		}
		return newClassedError("TypeError", "unknown operator: -%s", node, ctx, right.Type())
	default:
		return newClassedError("TypeError", "unknown operator: %s%s", node, ctx, operator, right.Type())
	}
}

func evalInfixExpression(
	operator string,
	left, right object.Object,
	node ast.Node,
	ctx *CallContext,
	env *object.Environment,
) object.Object {
	// Fast path: if both operands are already raw primitives (most common case in loops),
	// skip unwrapPrimitive entirely and go straight to type-specific evaluation.
	if leftInt, ok := left.(*object.Integer); ok {
		if rightInt, ok := right.(*object.Integer); ok {
			return evalIntegerInfixExpression(operator, leftInt, rightInt, node, ctx, env)
		}
	}
	// Equality and membership have one definition for every type, so they
	// are answered before any type-specific path can answer differently.
	switch operator {
	case "==":
		return nativeBoolToBooleanObject(valuesEqual(left, right))
	case "!=":
		return nativeBoolToBooleanObject(!valuesEqual(left, right))
	case "in", "not in":
		result := evalInOperator(unwrapPrimitive(left), unwrapPrimitive(right), node, ctx)
		if b, ok := result.(*object.Boolean); ok && operator == "not in" {
			return nativeBoolToBooleanObject(!b.Value)
		}
		return result
	}

	if leftBool, ok := left.(*object.Boolean); ok {
		if rightBool, ok := right.(*object.Boolean); ok {
			return evalBooleanInfixExpression(operator, leftBool, rightBool, node, ctx)
		}
	}
	if leftStr, ok := left.(*object.String); ok {
		if rightStr, ok := right.(*object.String); ok {
			return evalStringInfixExpression(operator, leftStr, rightStr, node, ctx, env)
		}
	}

	unwrappedLeft := unwrapPrimitive(left)
	unwrappedRight := unwrapPrimitive(right)

	switch {
	case unwrappedLeft.Type() == object.INTEGER_OBJ && unwrappedRight.Type() == object.INTEGER_OBJ:
		return evalIntegerInfixExpression(operator, unwrappedLeft, unwrappedRight, node, ctx, env)
	case unwrappedLeft.Type() == object.BOOLEAN_OBJ && unwrappedRight.Type() == object.BOOLEAN_OBJ:
		return evalBooleanInfixExpression(operator, unwrappedLeft, unwrappedRight, node, ctx)
	case unwrappedLeft.Type() == object.STRING_OBJ && unwrappedRight.Type() == object.STRING_OBJ:
		return evalStringInfixExpression(operator, unwrappedLeft, unwrappedRight, node, ctx, env)
	case unwrappedLeft.Type() == object.STRING_OBJ && unwrappedRight.Type() == object.INTEGER_OBJ:
		// String multiplication: "hello" * 3
		if operator == "*" {
			return repeatSequence(unwrappedLeft, unwrappedRight.(*object.Integer).Value, node, ctx, env)
		}
		return newClassedError("TypeError", "unsupported operation: %s %s %s", node, ctx, unwrappedLeft.Type(), operator, unwrappedRight.Type())
	case unwrappedLeft.Type() == object.INTEGER_OBJ && unwrappedRight.Type() == object.STRING_OBJ:
		// Integer * string: 3 * "hello"
		if operator == "*" {
			return repeatSequence(unwrappedRight, unwrappedLeft.(*object.Integer).Value, node, ctx, env)
		}
		return newClassedError("TypeError", "unsupported operation: %s %s %s", node, ctx, unwrappedLeft.Type(), operator, unwrappedRight.Type())
	case operator == "*" && unwrappedLeft.Type() == object.TUPLE_OBJ && unwrappedRight.Type() == object.INTEGER_OBJ:
		return repeatSequence(unwrappedLeft, unwrappedRight.(*object.Integer).Value, node, ctx, env)
	case operator == "*" && unwrappedLeft.Type() == object.INTEGER_OBJ && unwrappedRight.Type() == object.TUPLE_OBJ:
		return repeatSequence(unwrappedRight, unwrappedLeft.(*object.Integer).Value, node, ctx, env)
	case unwrappedLeft == object.NONE && unwrappedRight == object.NONE:
		return nativeBoolToBooleanObject(operator == "==")
	case unwrappedLeft.Type() == object.ARRAY_OBJ && unwrappedRight.Type() == object.ARRAY_OBJ:
		if operator == "+" {
			leftArr := unwrappedLeft.(*object.Array)
			rightArr := unwrappedRight.(*object.Array)
			combined := make([]object.Object, len(leftArr.Elements)+len(rightArr.Elements))
			copy(combined, leftArr.Elements)
			copy(combined[len(leftArr.Elements):], rightArr.Elements)
			return &object.Array{Elements: combined}
		}
		return newClassedError("TypeError", "unknown operator for arrays: %s", node, ctx, operator)
	case unwrappedLeft.Type() == object.ARRAY_OBJ && unwrappedRight.Type() == object.INTEGER_OBJ:
		// Array multiplication: [1, 2] * 3
		if operator == "*" {
			return repeatSequence(unwrappedLeft, unwrappedRight.(*object.Integer).Value, node, ctx, env)
		}
		return newClassedError("TypeError", "unsupported operation: %s %s %s", node, ctx, unwrappedLeft.Type(), operator, unwrappedRight.Type())
	case unwrappedLeft.Type() == object.INTEGER_OBJ && unwrappedRight.Type() == object.ARRAY_OBJ:
		// Integer * array: 3 * [1, 2]
		if operator == "*" {
			return repeatSequence(unwrappedRight, unwrappedLeft.(*object.Integer).Value, node, ctx, env)
		}
		return newClassedError("TypeError", "unsupported operation: %s %s %s", node, ctx, unwrappedLeft.Type(), operator, unwrappedRight.Type())
	case unwrappedLeft == object.NONE || unwrappedRight == object.NONE:
		if operator == "==" {
			return nativeBoolToBooleanObject(false)
		} else if operator == "!=" {
			return nativeBoolToBooleanObject(true)
		}
		return newClassedError("TypeError", "operation not supported with None: %s", node, ctx, operator)
	case left.Type() == object.INSTANCE_OBJ && right.Type() == object.INSTANCE_OBJ:
		// Handle instance operations specially
		leftInstance := left.(*object.Instance)
		rightInstance := right.(*object.Instance)

		// Check if both are primitive wrapper instances (Float, Integer, String, Boolean)
		// and delegate to unwrapped primitive operations
		isPrimitiveWrapper := func(grimName string) bool {
			return grimName == "Float" || grimName == "Integer" || grimName == "String" || grimName == "Boolean"
		}

		if isPrimitiveWrapper(leftInstance.Grimoire.Name) && isPrimitiveWrapper(rightInstance.Grimoire.Name) {
			// Use unwrapped primitives for the operation
			return evalInfixExpression(operator, unwrappedLeft, unwrappedRight, node, ctx, env)
		}

		// Check if both are Array instances and handle concatenation
		if leftInstance.Grimoire.Name == "Array" && rightInstance.Grimoire.Name == "Array" && operator == "+" {
			// Get the actual arrays from the instances
			var leftArray, rightArray *object.Array

			if leftElements, exists := leftInstance.Env.Get("elements"); exists {
				if arr, isArray := leftElements.(*object.Array); isArray {
					leftArray = arr
				} else if elemInstance, isInstance := leftElements.(*object.Instance); isInstance {
					if innerValue, innerExists := elemInstance.Env.Get("value"); innerExists {
						if arr, isArray := innerValue.(*object.Array); isArray {
							leftArray = arr
						}
					}
				}
			}

			if rightElements, exists := rightInstance.Env.Get("elements"); exists {
				if arr, isArray := rightElements.(*object.Array); isArray {
					rightArray = arr
				} else if elemInstance, isInstance := rightElements.(*object.Instance); isInstance {
					if innerValue, innerExists := elemInstance.Env.Get("value"); innerExists {
						if arr, isArray := innerValue.(*object.Array); isArray {
							rightArray = arr
						}
					}
				}
			}

			if leftArray != nil && rightArray != nil {
				combined := make([]object.Object, len(leftArray.Elements)+len(rightArray.Elements))
				copy(combined, leftArray.Elements)
				copy(combined[len(leftArray.Elements):], rightArray.Elements)
				result := &object.Array{Elements: combined}

				// Wrap the result back as an Array instance if we're in an environment with Array grimoire
				if ctx != nil && ctx.env != nil {
					return wrapPrimitive(result, ctx.env, ctx)
				}
				return result
			}
		}

		// If not handled above, fall through to type mismatch error
		hint := getConversionHint(right.Type(), left.Type())
		if hint != "" {
			return newClassedError("TypeError", "type mismatch: %s %s %s. %s", node, ctx,
				left.Type(), operator, right.Type(), hint)
		}
		return newClassedError("TypeError", "type mismatch: %s %s %s", node, ctx,
			left.Type(), operator, right.Type())
	// String-Boolean comparison: empty string is falsy, non-empty is truthy
	case unwrappedLeft.Type() == object.STRING_OBJ && unwrappedRight.Type() == object.BOOLEAN_OBJ:
		if operator == "==" || operator == "!=" {
			strVal := unwrappedLeft.(*object.String).Value
			boolVal := unwrappedRight.(*object.Boolean).Value
			// Empty string is false, non-empty is true
			strAsBool := strVal != ""
			if operator == "==" {
				return nativeBoolToBooleanObject(strAsBool == boolVal)
			}
			return nativeBoolToBooleanObject(strAsBool != boolVal)
		}
		return newClassedError("TypeError", "unsupported operation: %s %s %s", node, ctx, unwrappedLeft.Type(), operator, unwrappedRight.Type())
	case unwrappedLeft.Type() == object.BOOLEAN_OBJ && unwrappedRight.Type() == object.STRING_OBJ:
		if operator == "==" || operator == "!=" {
			boolVal := unwrappedLeft.(*object.Boolean).Value
			strVal := unwrappedRight.(*object.String).Value
			// Empty string is false, non-empty is true
			strAsBool := strVal != ""
			if operator == "==" {
				return nativeBoolToBooleanObject(boolVal == strAsBool)
			}
			return nativeBoolToBooleanObject(boolVal != strAsBool)
		}
		return newClassedError("TypeError", "unsupported operation: %s %s %s", node, ctx, unwrappedLeft.Type(), operator, unwrappedRight.Type())
	case isNumeric(unwrappedLeft) && isNumeric(unwrappedRight):
		leftVal := toFloat(unwrappedLeft)
		rightVal := toFloat(unwrappedRight)
		switch operator {
		case "+":
			return &object.Float{Value: leftVal + rightVal}
		case "-":
			return &object.Float{Value: leftVal - rightVal}
		case "*":
			return &object.Float{Value: leftVal * rightVal}
		case "/":
			if rightVal == 0 {
				return newClassedError("ZeroDivisionError", "division by zero", node, ctx)
			}
			return &object.Float{Value: leftVal / rightVal}
		case "//":
			if rightVal == 0 {
				return newClassedError("ZeroDivisionError", "division by zero", node, ctx)
			}
			return &object.Float{Value: math.Floor(leftVal / rightVal)}
		case "%":
			if rightVal == 0 {
				return newClassedError("ZeroDivisionError", "modulo by zero", node, ctx)
			}
			return &object.Float{Value: leftVal - rightVal*math.Floor(leftVal/rightVal)}
		case "**":
			return &object.Float{Value: math.Pow(leftVal, rightVal)}
		case "<":
			return nativeBoolToBooleanObject(leftVal < rightVal)
		case ">":
			return nativeBoolToBooleanObject(leftVal > rightVal)
		case "<=":
			return nativeBoolToBooleanObject(leftVal <= rightVal)
		case ">=":
			return nativeBoolToBooleanObject(leftVal >= rightVal)
		case "==":
			return nativeBoolToBooleanObject(leftVal == rightVal)
		case "!=":
			return nativeBoolToBooleanObject(leftVal != rightVal)
		default:
			return newClassedError("TypeError", "unknown operator: %s %s %s", node, ctx,
				left.Type(), operator, right.Type())
		}
	case unwrappedLeft.Type() != unwrappedRight.Type():
		hint := getConversionHint(unwrappedRight.Type(), unwrappedLeft.Type())
		if hint != "" {
			return newClassedError("TypeError", "type mismatch: %s %s %s. %s", node, ctx,
				unwrappedLeft.Type(), operator, unwrappedRight.Type(), hint)
		}
		return newClassedError("TypeError", "type mismatch: %s %s %s", node, ctx,
			unwrappedLeft.Type(), operator, unwrappedRight.Type())
	}

	hint := getConversionHint(right.Type(), left.Type())
	if hint != "" {
		return newErrorWithTrace(
			"unknown operator or type mismatch: %s %s %s. %s",
			node, ctx,
			left.Type(),
			operator,
			right.Type(),
			hint,
		)
	}
	return newErrorWithTrace(
		"unknown operator or type mismatch: %s %s %s",
		node, ctx,
		left.Type(),
		operator,
		right.Type(),
	)
}

func toFloat(obj object.Object) float64 {
	switch obj := obj.(type) {
	case *object.Integer:
		return float64(obj.Value)
	case *object.Float:
		return obj.Value
	default:
		return 0.0
	}
}

func evalStringInfixExpression(
	operator string,
	left, right object.Object,
	node ast.Node,
	ctx *CallContext,
	env *object.Environment,
) object.Object {
	leftVal := left.(*object.String).Value
	rightVal := right.(*object.String).Value

	switch operator {
	case "+":
		return &object.String{Value: leftVal + rightVal}
	case "==":
		return nativeBoolToBooleanObject(leftVal == rightVal)
	case "!=":
		return nativeBoolToBooleanObject(leftVal != rightVal)
	case "<":
		return nativeBoolToBooleanObject(leftVal < rightVal)
	case ">":
		return nativeBoolToBooleanObject(leftVal > rightVal)
	case "<=":
		return nativeBoolToBooleanObject(leftVal <= rightVal)
	case ">=":
		return nativeBoolToBooleanObject(leftVal >= rightVal)
	default:
		return newClassedError("TypeError", "unknown operator: %s %s %s",
			node, ctx, left.Type(), operator, right.Type())
	}
}

func evalBooleanInfixExpression(
	operator string,
	left, right object.Object,
	node ast.Node,
	ctx *CallContext,
) object.Object {
	leftVal := left.(*object.Boolean).Value
	rightVal := right.(*object.Boolean).Value
	switch operator {
	case "==":
		return nativeBoolToBooleanObject(leftVal == rightVal)
	case "!=":
		return nativeBoolToBooleanObject(leftVal != rightVal)
	default:
		return newClassedError("TypeError", "unknown operator: %s %s %s",
			node, ctx, left.Type(), operator, right.Type())
	}
}

func evalPrefixIncrementDecrement(
	operator string,
	node *ast.PrefixExpression,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	_, updated := stepVariable(operator, "prefix", node.Right, node, env, ctx)
	return updated
}

func evalPostfixIncrementDecrement(
	operator string,
	node *ast.PostfixExpression,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	old, updated := stepVariable(operator, "postfix", node.Left, node, env, ctx)
	if isError(updated) {
		return updated
	}
	return old
}

// stepVariable implements ++ and --: it returns the old and new values, or an
// error as the second result.
func stepVariable(
	operator, form string,
	target ast.Expression,
	node ast.Node,
	env *object.Environment,
	ctx *CallContext,
) (object.Object, object.Object) {
	ident, ok := target.(*ast.Identifier)
	if !ok {
		return nil, newErrorWithTrace("%s '%s' operator requires a variable", node, ctx, form, operator)
	}
	if err := checkRebindable(env, ident.Value, node, ctx); err != nil {
		return nil, err
	}
	cur, _ := env.Get(ident.Value)
	old, ok := unwrapPrimitive(cur).(*object.Integer)
	if !ok {
		return nil, newClassedError("TypeError", "%s '%s' operator requires an integer variable '%s'",
			node, ctx, form, operator, ident.Value)
	}
	delta := int64(1)
	if operator == "--" {
		delta = -1
	}
	next, fits := addInt64(old.Value, delta)
	if !fits {
		return nil, newClassedError("OverflowError", "integer overflow: %s%s", node, ctx, ident.Value, operator)
	}
	updated := object.NewInteger(next)
	if inst, ok := cur.(*object.Instance); ok {
		inst.Env.Set("value", updated)
	} else {
		env.SetWithGlobalCheck(ident.Value, updated)
	}
	return old, updated
}

func evalBangOperatorExpression(
	right object.Object,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	switch right {
	case TRUE:
		return FALSE
	case FALSE:
		return TRUE
	case NONE:
		return TRUE
	default:
		return FALSE
	}
}

func evalIntegerInfixExpression(
	operator string,
	left, right object.Object,
	node ast.Node,
	ctx *CallContext,
	env *object.Environment,
) object.Object {
	a := left.(*object.Integer).Value
	b := right.(*object.Integer).Value
	overflow := func() object.Object {
		return newClassedError("OverflowError", "integer overflow: %d %s %d does not fit in 64 bits", node, ctx, a, operator, b)
	}
	checked := func(v int64, ok bool) object.Object {
		if !ok {
			return overflow()
		}
		return object.NewInteger(v)
	}

	switch operator {
	case "+":
		return checked(addInt64(a, b))
	case "-":
		return checked(subInt64(a, b))
	case "*":
		return checked(mulInt64(a, b))
	case "/":
		if b == 0 {
			return newClassedError("ZeroDivisionError", "division by zero", node, ctx)
		}
		return &object.Float{Value: float64(a) / float64(b)}
	case "//":
		if b == 0 {
			return newClassedError("ZeroDivisionError", "integer division by zero", node, ctx)
		}
		if a == math.MinInt64 && b == -1 {
			return overflow()
		}
		q := a / b
		if a%b != 0 && (a < 0) != (b < 0) {
			q-- // floor, not truncation: -7 // 2 == -4
		}
		return object.NewInteger(q)
	case "%":
		if b == 0 {
			return newClassedError("ZeroDivisionError", "modulo by zero", node, ctx)
		}
		if b == -1 {
			return object.NewInteger(0)
		}
		m := a % b
		if m != 0 && (m < 0) != (b < 0) {
			m += b // result takes the divisor's sign: -7 % 3 == 2
		}
		return object.NewInteger(m)
	case "**":
		if b < 0 {
			return &object.Float{Value: math.Pow(float64(a), float64(b))}
		}
		return checked(powInt64(a, b))
	case "<":
		return nativeBoolToBooleanObject(a < b)
	case ">":
		return nativeBoolToBooleanObject(a > b)
	case "<=":
		return nativeBoolToBooleanObject(a <= b)
	case ">=":
		return nativeBoolToBooleanObject(a >= b)
	case "==":
		return nativeBoolToBooleanObject(a == b)
	case "!=":
		return nativeBoolToBooleanObject(a != b)
	case "<<":
		if b < 0 {
			return newClassedError("ValueError", "negative shift count", node, ctx)
		}
		if a == 0 {
			return object.NewInteger(0)
		}
		if b >= 63 || (a<<b)>>b != a {
			return overflow()
		}
		return object.NewInteger(a << b)
	case ">>":
		if b < 0 {
			return newClassedError("ValueError", "negative shift count", node, ctx)
		}
		if b >= 63 {
			if a < 0 {
				return object.NewInteger(-1)
			}
			return object.NewInteger(0)
		}
		return object.NewInteger(a >> b)
	case "&":
		return object.NewInteger(a & b)
	case "^":
		return object.NewInteger(a ^ b)
	case "|":
		return object.NewInteger(a | b)
	case "in", "not in":
		return newClassedError("TypeError", "'in' operator not supported for INTEGER", node, ctx)
	default:
		return newClassedError("TypeError", "unknown operator: %s %s %s", node, ctx, left.Type(), operator, right.Type())
	}
}

func addInt64(a, b int64) (int64, bool) {
	c := a + b
	return c, (c > a) == (b > 0)
}

func subInt64(a, b int64) (int64, bool) {
	c := a - b
	return c, (c < a) == (b > 0)
}

func mulInt64(a, b int64) (int64, bool) {
	if a == 0 || b == 0 {
		return 0, true
	}
	if (a == -1 && b == math.MinInt64) || (b == -1 && a == math.MinInt64) {
		return 0, false
	}
	c := a * b
	return c, c/b == a
}

// powInt64 is exponentiation by squaring: exact, O(log exp) multiplications.
func powInt64(base, exp int64) (int64, bool) {
	result := int64(1)
	for exp > 0 {
		var ok bool
		if exp&1 == 1 {
			if result, ok = mulInt64(result, base); !ok {
				return 0, false
			}
		}
		exp >>= 1
		if exp > 0 {
			if base, ok = mulInt64(base, base); !ok {
				return 0, false
			}
		}
	}
	return result, true
}

// compoundOperators are the "x op= y" forms, each meaning "x = x op y".
var compoundOperators = map[string]bool{
	"+=": true, "-=": true, "*=": true, "/=": true, "//=": true, "%=": true, "**=": true,
}

// valuesEqual is the language's single definition of equality. It backs
// ==, !=, in, match, check() and the array search methods.
func valuesEqual(a, b object.Object) bool {
	a, b = unwrapPrimitive(a), unwrapPrimitive(b)
	if isNumeric(a) && isNumeric(b) {
		if x, ok := a.(*object.Integer); ok {
			if y, ok := b.(*object.Integer); ok {
				return x.Value == y.Value
			}
		}
		return toFloat(a) == toFloat(b)
	}
	switch x := a.(type) {
	case *object.Range: // equal when they produce the same items
		y, ok := b.(*object.Range)
		if !ok || x.Len() != y.Len() {
			return false
		}
		n := x.Len()
		return n == 0 || x.Start == y.Start && (n == 1 || x.Step == y.Step)
	case *object.String:
		y, ok := b.(*object.String)
		return ok && x.Value == y.Value
	case *object.Boolean:
		y, ok := b.(*object.Boolean)
		return ok && x.Value == y.Value
	case *object.None:
		_, ok := b.(*object.None)
		return ok
	case *object.Array:
		y, ok := b.(*object.Array)
		return ok && elementsEqual(x.Elements, y.Elements)
	case *object.Tuple:
		y, ok := b.(*object.Tuple)
		return ok && elementsEqual(x.Elements, y.Elements)
	case *object.Hash:
		y, ok := b.(*object.Hash)
		if !ok || len(x.Pairs) != len(y.Pairs) {
			return false
		}
		for k, p := range x.Pairs {
			q, ok := y.Pairs[k]
			if !ok || !valuesEqual(p.Value, q.Value) {
				return false
			}
		}
		return true
	}
	return a == b
}

func elementsEqual(a, b []object.Object) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !valuesEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

func evalCompoundAssignment(
	node *ast.InfixExpression,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	op := strings.TrimSuffix(node.Operator, "=")
	apply := func(cur object.Object) object.Object {
		rightVal := Eval(node.Right, env, ctx)
		if isError(rightVal) {
			return rightVal
		}
		return evalInfixExpression(op, cur, rightVal, node, ctx, env)
	}

	switch target := node.Left.(type) {
	case *ast.Identifier:
		if err := checkRebindable(env, target.Value, node, ctx); err != nil {
			return err
		}
		cur, _ := env.Get(target.Value)
		newVal := apply(cur)
		if isError(newVal) {
			return newVal
		}
		env.SetWithGlobalCheck(target.Value, newVal)
		return newVal

	case *ast.DotExpression:
		inst, ok := Eval(target.Left, env, ctx).(*object.Instance)
		if !ok {
			return newClassedError("AttributeError", "cannot assign attribute on non-instance", node, ctx)
		}
		cur, ok := inst.Env.GetLocal(target.Right.Value)
		if !ok {
			return newClassedError("AttributeError", "undefined attribute: %s", node, ctx, target.Right.Value)
		}
		newVal := apply(cur)
		if isError(newVal) {
			return newVal
		}
		inst.Env.Set(target.Right.Value, newVal)
		return newVal

	case *ast.IndexExpression:
		container := Eval(target.Left, env, ctx)
		if isError(container) {
			return container
		}
		index := Eval(target.Index, env, ctx)
		if isError(index) {
			return index
		}
		cur := evalIndexExpression(container, index, node, ctx)
		if isError(cur) {
			return cur
		}
		newVal := apply(cur)
		if isError(newVal) {
			return newVal
		}
		return evalIndexAssignment(container, index, newVal, node, ctx)
	}
	return newErrorWithTrace("invalid assignment target: %s", node, ctx, node.Left.String())
}

func evalIfExpression(
	ie *ast.IfStatement,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	condition := Eval(ie.Condition, env, ctx)

	if isError(condition) {
		return condition
	}

	if isTruthy(condition) {
		ifCtx := &CallContext{
			FunctionName: "if_block",
			Node:         ie.Consequence,
			Parent:       ctx,
			env:          env,
		}
		return Eval(ie.Consequence, env, ifCtx)
	}

	for _, branch := range ie.OtherwiseBranches {
		condition = Eval(branch.Condition, env, ctx)
		if isError(condition) {
			return condition
		}
		if isTruthy(condition) {
			otherwiseCtx := &CallContext{
				FunctionName: "otherwise_block",
				Node:         branch.Consequence,
				Parent:       ctx,
				env:          env,
			}
			return Eval(branch.Consequence, env, otherwiseCtx)
		}
	}

	if ie.Alternative != nil {
		elseCtx := &CallContext{
			FunctionName: "else_block",
			Node:         ie.Alternative,
			Parent:       ctx,
			env:          env,
		}
		return Eval(ie.Alternative, env, elseCtx)
	}

	return NONE
}

// isError reports whether obj is an error that is propagating. It runs on
// nearly every value the interpreter produces, so it is one type switch.
func isError(obj object.Object) bool {
	switch e := obj.(type) {
	case *object.Error, *object.ErrorWithTrace:
		return true
	case *object.EnhancedError:
		return e.ErrorType == object.ERROR_OBJ || e.ErrorType == object.CUSTOM_ERROR_OBJ
	}
	return false
}

// isStopIterationError reports whether an iterator's next() signalled the end,
// by raising StopIteration as a class, an Error value or a plain string.
func isStopIterationError(obj object.Object) bool {
	if !isError(obj) {
		return false
	}
	name, _ := errorClass(obj)
	return name == "StopIteration" || strings.Contains(errorMessage(obj), "StopIteration")
}

func evalWhileStatement(
	node *ast.WhileStatement,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	loopCtx := &CallContext{FunctionName: "while_loop", Node: node, Parent: ctx, env: env}
	for {
		condition := Eval(node.Condition, env, loopCtx)
		if isError(condition) {
			return condition
		}
		if !isTruthy(condition) {
			break
		}
		exit, stopped := runLoopBody(node.Body, env, loopCtx)
		if exit != nil {
			return exit
		}
		if stopped {
			return NONE // stop skips the else clause
		}
	}
	return runLoopElse(node.Alternative, env, ctx)
}

func evalForStatement(
	fs *ast.ForStatement,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	iterable := Eval(fs.Iterable, env, ctx)
	if isError(iterable) {
		return iterable
	}
	loopCtx := &CallContext{FunctionName: "for_loop", Node: fs, Parent: ctx, env: env}

	var exit object.Object
	stopped := false
	if err := iterate(iterable, fs, env, loopCtx, func(item object.Object) bool {
		if exit = bindLoopVariable(fs.Variable, item, env, fs, ctx); exit != nil {
			return false
		}
		exit, stopped = runLoopBody(fs.Body, env, loopCtx)
		return exit == nil && !stopped
	}); err != nil {
		return err
	}
	if exit != nil {
		return exit
	}
	if stopped {
		return NONE
	}
	return runLoopElse(fs.Alternative, env, ctx)
}

// runLoopBody runs one iteration. exit is a return value or error that must
// leave the loop's function; stopped reports a `stop`. `skip` is neither.
func runLoopBody(body *ast.BlockStatement, env *object.Environment, ctx *CallContext) (exit object.Object, stopped bool) {
	if body == nil {
		return nil, false
	}
	res := Eval(body, env, ctx)
	if res == nil {
		return nil, false
	}
	switch res.Type() {
	case object.STOP.Type():
		return nil, true
	case object.SKIP.Type():
		return nil, false
	case object.RETURN_VALUE_OBJ:
		return res, false
	}
	if isError(res) {
		return res, false
	}
	return nil, false
}

// runLoopElse runs a loop's else clause, which executes only when the loop
// finished without `stop`.
func runLoopElse(alt *ast.BlockStatement, env *object.Environment, ctx *CallContext) object.Object {
	if alt == nil {
		return NONE
	}
	res := Eval(alt, env, ctx)
	if res != nil && (res.Type() == object.RETURN_VALUE_OBJ || isError(res) ||
		res.Type() == object.STOP.Type() || res.Type() == object.SKIP.Type()) {
		return res // control flow belongs to whatever encloses the loop
	}
	return NONE
}

// iterate feeds each item of v to yield, in order, until yield returns false.
// It is the one definition of "iterable": arrays, tuples, strings (by
// character), hashes (by key, insertion order), Array/String instances, and
// any instance implementing iter()/next() with StopIteration.
func iterate(v object.Object, node ast.Node, env *object.Environment, ctx *CallContext, yield func(object.Object) bool) object.Object {
	if inst, ok := v.(*object.Instance); ok {
		if _, has := inst.Grimoire.Methods["iter"]; has {
			it := evalGrimoireMethodCall(inst, "iter", nil, env, ctx)
			if isError(it) {
				return it
			}
			iterator, ok := it.(*object.Instance)
			if !ok {
				return newClassedError("TypeError", "iter() must return an iterator instance, got %s", node, ctx, getObjectTypeString(it))
			}
			if _, has := iterator.Grimoire.Methods["next"]; !has {
				return newClassedError("TypeError", "iterator %s has no next() method", node, ctx, iterator.Grimoire.Name)
			}
			for {
				item := evalGrimoireMethodCall(iterator, "next", nil, env, ctx)
				if isStopIterationError(item) {
					return nil
				}
				if isError(item) {
					return item
				}
				if !yield(item) {
					return nil
				}
			}
		}
		if v = unwrapPrimitive(inst); v == inst {
			return newClassedError("TypeError", "%s instance is not iterable", node, ctx, inst.Grimoire.Name)
		}
	}

	var items []object.Object
	switch c := v.(type) {
	case *object.Range:
		for i, n := int64(0), c.Len(); i < n; i++ { // by index: no overflow at the int64 limits
			if !yield(object.NewInteger(c.At(i))) {
				return nil
			}
		}
		return nil
	case *object.Array:
		items = c.Elements
	case *object.Tuple:
		items = c.Elements
	case *object.String:
		for _, r := range c.Value {
			if !yield(&object.String{Value: string(r)}) {
				return nil
			}
		}
		return nil
	case *object.Hash:
		for _, pair := range c.OrderedPairs() {
			items = append(items, pair.Key)
		}
	default:
		return newClassedError("TypeError", "'%s' object is not iterable", node, ctx, getObjectTypeString(v))
	}
	for _, item := range items {
		if !yield(item) {
			return nil
		}
	}
	return nil
}

// bindLoopVariable assigns one loop item to the loop target, unpacking
// tuple targets. ".." discards a value.
func bindLoopVariable(target ast.Expression, item object.Object, env *object.Environment, node ast.Node, ctx *CallContext) object.Object {
	return assignTo(target, item, nil, node, env, ctx)
}

// evalInOperator handles "in" operator for membership testing across different container types
func evalInOperator(
	left, right object.Object,
	node ast.Node,
	ctx *CallContext,
) object.Object {
	switch container := right.(type) {
	case *object.Range:
		switch v := unwrapPrimitive(left).(type) {
		case *object.Integer:
			return nativeBoolToBooleanObject(container.Contains(v.Value))
		case *object.Float:
			return nativeBoolToBooleanObject(v.Value == math.Trunc(v.Value) && math.Abs(v.Value) < 1<<63 && container.Contains(int64(v.Value)))
		case *object.Boolean:
			return nativeBoolToBooleanObject(container.Contains(boolToInt(v.Value).Value))
		}
		return FALSE
	case *object.String:
		// Check if left is a substring or character in the string
		if leftStr, ok := left.(*object.String); ok {
			contains := strings.Contains(container.Value, leftStr.Value)
			return nativeBoolToBooleanObject(contains)
		}
		return newClassedError("TypeError", "'in' operator with string requires string on left side, got %s", node, ctx, left.Type())

	case *object.Array:
		for _, elem := range container.Elements {
			if valuesEqual(left, elem) {
				return TRUE
			}
		}
		return FALSE

	case *object.Tuple:
		for _, elem := range container.Elements {
			if valuesEqual(left, elem) {
				return TRUE
			}
		}
		return FALSE

	case *object.Hash:
		// Check if key exists in hash
		hashKey, ok := left.(object.Hashable)
		if !ok {
			return newClassedError("TypeError", "unusable as hash key: %T", node, ctx, left)
		}
		_, exists := container.Pairs[hashKey.HashKey()]
		return nativeBoolToBooleanObject(exists)

	case *object.Instance:
		// Handle wrapped containers
		if container.Grimoire.Name == "String" {
			if valueObj, ok := container.Env.Get("value"); ok {
				if str, ok := valueObj.(*object.String); ok {
					if leftStr, ok := left.(*object.String); ok {
						contains := strings.Contains(str.Value, leftStr.Value)
						return nativeBoolToBooleanObject(contains)
					}
					return newClassedError("TypeError", "'in' operator with string requires string on left side, got %s", node, ctx, left.Type())
				}
			}
		} else if container.Grimoire.Name == "Array" {
			if elementsObj, ok := container.Env.Get("elements"); ok {
				if arr, ok := elementsObj.(*object.Array); ok {
					for _, elem := range arr.Elements {
						if valuesEqual(left, elem) {
							return nativeBoolToBooleanObject(true)
						}
					}
					return nativeBoolToBooleanObject(false)
				}
			}
		}
		return newClassedError("TypeError", "'in' operator not supported for %s instance", node, ctx, container.Grimoire.Name)

	default:
		return newClassedError("TypeError", "'in' operator not supported for %s", node, ctx, right.Type())
	}
}

// Helper function to process array iteration with variable unpacking and loop body execution

// resolveImportPath searches for an import file with smart resolution
// sourceFile is the file containing the import statement (used for relative import resolution)
func resolveImportPath(importPath string, sourceFile string) (string, error) {
	// Get current working directory as fallback
	currentDir, err := os.Getwd()
	if err != nil {
		currentDir = "."
	}

	// Handle relative imports explicitly (starts with . or ..)
	if strings.HasPrefix(importPath, "./") || strings.HasPrefix(importPath, "../") {
		// For relative imports, use the source file's directory if available
		resolveDir := currentDir
		if sourceFile != "" {
			resolveDir = filepath.Dir(sourceFile)
		}
		return resolveRelativeImport(importPath, resolveDir)
	}

	// Check if this looks like a package import
	// Pattern analysis:
	// - "packagename.filename" -> package import (look in carrion_modules)
	// - "filename" -> local file (look in current dir first)
	// - "path/filename" -> explicit path

	return resolvePackageOrFileImport(importPath, currentDir)
}

// resolveRelativeImport handles relative imports like ../file or ./file
func resolveRelativeImport(importPath, currentDir string) (string, error) {
	// Remove any .crl extension if provided
	cleanPath := strings.TrimSuffix(importPath, ".crl")

	// Resolve the relative path
	fullPath := filepath.Join(currentDir, cleanPath+".crl")
	absPath, err := filepath.Abs(fullPath)
	if err != nil {
		return "", fmt.Errorf("could not resolve relative path %s: %v", importPath, err)
	}

	if _, err := os.Stat(absPath); err == nil {
		return absPath, nil
	}

	return "", fmt.Errorf("relative import not found: %s", importPath)
}

// resolvePackageOrFileImport handles package and file imports with smart resolution
func resolvePackageOrFileImport(importPath, currentDir string) (string, error) {
	// Define search paths in order of priority
	searchPaths := []string{
		// 1. Current directory (for local files)
		currentDir,
		// 2. Local project modules
		filepath.Join(currentDir, "carrion_modules"),
		// 3. Global bifrost modules
		"/usr/bin/carrion_modules",
		// 4. User-specific packages (~/.carrion/packages)
		getUserCarrionPackages(),
		// 5. Shared global packages (/usr/local/share/carrion/lib)
		getSharedGlobalPackages(),
	}

	// Smart import resolution logic
	if strings.Contains(importPath, "/") {
		// Explicit path provided - try as package/file structure
		return resolveExplicitPath(importPath, searchPaths)
	} else {
		// Simple name - could be local file or package
		return resolveSimpleName(importPath, searchPaths, currentDir)
	}
}

// resolveExplicitPath handles imports with slashes like "package/file" or "path/to/file"
func resolveExplicitPath(importPath string, searchPaths []string) (string, error) {
	parts := strings.Split(importPath, "/")
	if len(parts) < 2 {
		return "", fmt.Errorf("invalid explicit path: %s", importPath)
	}

	packageName := parts[0]
	subPath := strings.Join(parts[1:], "/")

	// Try each search path for package structure
	for _, basePath := range searchPaths {
		if basePath == "" {
			continue
		}

		// Try versioned package structure: basePath/package/version/src/file.crl
		packagePath := filepath.Join(basePath, packageName)
		if versions, err := getLatestPackageVersion(packagePath); err == nil && len(versions) > 0 {
			latestVersion := versions[len(versions)-1]
			versionedPath := filepath.Join(packagePath, latestVersion, "src", subPath+".crl")
			if _, err := os.Stat(versionedPath); err == nil {
				return versionedPath, nil
			}
		}

		// Try direct path: basePath/package/file.crl
		directPath := filepath.Join(basePath, importPath+".crl")
		if _, err := os.Stat(directPath); err == nil {
			return directPath, nil
		}
	}

	return "", fmt.Errorf("explicit path import not found: %s", importPath)
}

// resolveSimpleName handles simple imports like "filename" - looks for local files first, then packages
func resolveSimpleName(importPath string, searchPaths []string, currentDir string) (string, error) {
	// First, try as a local file in current directory
	localPath := filepath.Join(currentDir, importPath+".crl")
	if _, err := os.Stat(localPath); err == nil {
		return localPath, nil
	}

	// Then try as a package name in each search location
	for i, basePath := range searchPaths {
		if basePath == "" {
			continue
		}

		// Skip current directory since we already tried it
		if i == 0 {
			continue
		}

		// Look for package with this name
		packagePath := filepath.Join(basePath, importPath)
		if versions, err := getLatestPackageVersion(packagePath); err == nil && len(versions) > 0 {
			latestVersion := versions[len(versions)-1]

			// Try common entry points in package
			possibleEntries := []string{
				filepath.Join(packagePath, latestVersion, "src", importPath+".crl"),
				filepath.Join(packagePath, latestVersion, "src", "main.crl"),
				filepath.Join(packagePath, latestVersion, "src", "index.crl"),
			}

			for _, entryPath := range possibleEntries {
				if _, err := os.Stat(entryPath); err == nil {
					return entryPath, nil
				}
			}
		}

		// Try direct file path as fallback
		directPath := filepath.Join(basePath, importPath+".crl")
		if _, err := os.Stat(directPath); err == nil {
			return directPath, nil
		}
	}

	return "", fmt.Errorf("no module named '%s'", importPath)
}

// getUserCarrionPackages returns the user-specific Carrion packages directory
func getUserCarrionPackages() string {
	if home := os.Getenv("CARRION_HOME"); home != "" {
		return filepath.Join(home, "packages")
	}

	userHome, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(userHome, ".carrion", "packages")
}

// getSharedGlobalPackages returns the shared global packages directory
func getSharedGlobalPackages() string {
	if runtime.GOOS == "windows" {
		if programData := os.Getenv("ProgramData"); programData != "" {
			return filepath.Join(programData, "Carrion", "lib")
		}
		return filepath.Join("C:", "ProgramData", "Carrion", "lib")
	}
	return "/usr/local/share/carrion/lib"
}

// getLatestPackageVersion returns sorted list of versions for a package
func getLatestPackageVersion(packagePath string) ([]string, error) {
	entries, err := os.ReadDir(packagePath)
	if err != nil {
		return nil, err
	}

	var versions []string
	for _, entry := range entries {
		if entry.IsDir() {
			versions = append(versions, entry.Name())
		}
	}

	// TODO: Sort by semantic version - for now just return alphabetical
	return versions, nil
}

func evalImportStatement(
	node *ast.ImportStatement,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	// Handle grimoire-only imports (import "GrimoireName")
	if node.FilePath.Value == "" && node.ClassName != nil {
		return evalGrimoireImport(node, env, ctx)
	}

	importPath := node.FilePath.Value

	// Get the source file from context for relative import resolution
	sourceFile := ""
	if ctx != nil {
		sourceFile = ctx.SourceFile
	}

	// Resolve the import path to an actual file
	resolvedPath, err := resolveImportPath(importPath, sourceFile)
	if err != nil {
		return newClassedError("ModuleNotFoundError", "%s", node, ctx, err)
	}

	// Check if file has already been parsed/evaluated
	// Use resolved path as the cache key to handle relative vs absolute paths correctly
	var importEnv *object.Environment
	if cachedEnv, alreadyImported := importedFiles[resolvedPath]; alreadyImported {
		// File already imported, reuse the cached environment
		// This allows multiple selective imports from the same file
		if envObj, ok := cachedEnv.(*object.Environment); ok {
			importEnv = envObj
		} else {
			// Shouldn't happen, but handle gracefully
			return newErrorWithTrace("internal error: cached import is not an environment", node, ctx)
		}
	} else {
		// First time importing this file, parse and evaluate it
		fileContent, err := os.ReadFile(resolvedPath)
		if err != nil {
			return newClassedError("ImportError", "could not read import file: %s", node, ctx, err)
		}

		l := lexer.NewWithFilename(string(fileContent), resolvedPath)
		p := parser.New(l)
		program := p.ParseProgram()

		if len(p.Errors()) > 0 {
			var errorDetails strings.Builder
			errorDetails.WriteString(fmt.Sprintf("parsing errors in imported file %s:\n", resolvedPath))
			for _, err := range p.Errors() {
				errorDetails.WriteString(fmt.Sprintf("- %s\n", err))
			}
			return newErrorWithTrace(errorDetails.String(), node, ctx)
		}

		importEnv = object.NewEnclosedEnvironment(env)
		importCtx := &CallContext{
			FunctionName:      "import_" + importPath,
			Node:              program,
			Parent:            ctx,
			env:               importEnv,
			IsDirectExecution: false,        // This is an import, not direct execution
			SourceFile:        resolvedPath, // Track source file for nested relative imports
		}

		evalResult := Eval(program, importEnv, importCtx)
		if isError(evalResult) {
			return newErrorWithTrace("error evaluating imported file %s: %s",
				node, ctx, resolvedPath, evalResult.Inspect())
		}

		// Cache the environment for future imports from this file
		importedFiles[resolvedPath] = importEnv
	}

	namespace := &object.Namespace{Env: importEnv}

	if node.ClassName != nil {
		// Selective import: import only the specified grimoire or spell
		itemName := node.ClassName.Value
		val, exists := importEnv.Get(itemName)
		if !exists {
			return newClassedError("ImportError", "'%s' not found in module '%s'",
				node, ctx, itemName, importPath)
		}
		// Allow importing grimoires, functions, or any other defined object
		// No type restriction - users can import whatever they define

		if node.Alias != nil {
			// Selective import with alias: bind the specific item to the alias
			env.Set(node.Alias.Value, val)
		} else {
			// Selective import without alias: bind to original name
			env.Set(itemName, val)
		}
	} else if node.Alias != nil {
		// Module import with alias: create a namespace
		env.Set(node.Alias.Value, namespace)
	} else {
		// Import all top-level definitions from the module
		// This includes grimoires, spells, and any other defined objects
		for _, name := range importEnv.GetNames() {
			// Skip internal/private names (those starting with double underscore)
			if !strings.HasPrefix(name, "__") {
				val, _ := importEnv.Get(name)
				env.Set(name, val)
			}
		}
	}

	return object.NONE
}

// evalGrimoireImport handles grimoire-only imports like import "HelloWorld" as hw
func evalGrimoireImport(
	node *ast.ImportStatement,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	grimoireName := node.ClassName.Value

	// Get current working directory
	currentDir, err := os.Getwd()
	if err != nil {
		currentDir = "."
	}

	// Define search paths for grimoire files
	searchPaths := []string{
		// 1. Current directory
		currentDir,
		// 2. Local project modules
		filepath.Join(currentDir, "carrion_modules"),
		// 3. Global carrion modules
		"/usr/bin/carrion_modules",
		// 4. User-specific packages
		getUserCarrionPackages(),
		// 5. Shared global packages
		getSharedGlobalPackages(),
	}

	// Search for files containing the grimoire
	var foundGrimoire object.Object
	var foundInFile string

	for _, searchPath := range searchPaths {
		if searchPath == "" {
			continue
		}

		// Look for .crl files in the search path
		files, err := findCarrionFiles(searchPath)
		if err != nil {
			continue
		}

		// Check each file for the grimoire
		for _, filePath := range files {
			// Skip if already imported
			if _, alreadyImported := importedFiles[filePath]; alreadyImported {
				continue
			}

			// Read and parse the file
			fileContent, err := os.ReadFile(filePath)
			if err != nil {
				continue
			}

			l := lexer.NewWithFilename(string(fileContent), filePath)
			p := parser.New(l)
			program := p.ParseProgram()

			if len(p.Errors()) > 0 {
				continue
			}

			// Evaluate the file in a temporary environment
			tempEnv := object.NewEnclosedEnvironment(env)
			tempCtx := &CallContext{
				FunctionName:      "import_search",
				Node:              program,
				Parent:            ctx,
				env:               tempEnv,
				IsDirectExecution: false,
			}

			evalResult := Eval(program, tempEnv, tempCtx)
			if isError(evalResult) {
				continue
			}

			// Check if the grimoire exists in this file
			if val, exists := tempEnv.Get(grimoireName); exists && val.Type() == object.GRIMOIRE_OBJ {
				foundGrimoire = val
				foundInFile = filePath
				break
			}
		}

		if foundGrimoire != nil {
			break
		}

		// Also check in bifrost package structure
		packagePaths, _ := findBifrostPackages(searchPath)
		for _, pkgPath := range packagePaths {
			mainFile := filepath.Join(pkgPath, "src", "main.crl")
			if _, err := os.Stat(mainFile); err != nil {
				continue
			}

			// Skip if already imported
			if _, alreadyImported := importedFiles[mainFile]; alreadyImported {
				continue
			}

			fileContent, err := os.ReadFile(mainFile)
			if err != nil {
				continue
			}

			l := lexer.NewWithFilename(string(fileContent), mainFile)
			p := parser.New(l)
			program := p.ParseProgram()

			if len(p.Errors()) > 0 {
				continue
			}

			tempEnv := object.NewEnclosedEnvironment(env)
			tempCtx := &CallContext{
				FunctionName:      "import_search",
				Node:              program,
				Parent:            ctx,
				env:               tempEnv,
				IsDirectExecution: false,
			}

			evalResult := Eval(program, tempEnv, tempCtx)
			if isError(evalResult) {
				continue
			}

			if val, exists := tempEnv.Get(grimoireName); exists && val.Type() == object.GRIMOIRE_OBJ {
				foundGrimoire = val
				foundInFile = mainFile
				break
			}
		}

		if foundGrimoire != nil {
			break
		}
	}

	if foundGrimoire == nil {
		return newClassedError("ImportError", "grimoire '%s' not found in any available module",
			node, ctx, grimoireName)
	}

	// Mark the file as imported
	importedFiles[foundInFile] = true

	// Bind the grimoire to the environment
	if node.Alias != nil {
		env.Set(node.Alias.Value, foundGrimoire)
	} else {
		env.Set(grimoireName, foundGrimoire)
	}

	return object.NONE
}

// findCarrionFiles finds all .crl files in a directory (non-recursive for current dir, limited recursion for modules)
func findCarrionFiles(dir string) ([]string, error) {
	var files []string

	// For current directory, only check top level
	currentDir, _ := os.Getwd()
	if dir == currentDir {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}

		for _, entry := range entries {
			if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".crl") {
				files = append(files, filepath.Join(dir, entry.Name()))
			}
		}
		return files, nil
	}

	// For other directories, do limited recursive search
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil // Skip errors
		}

		// Skip hidden directories
		if info.IsDir() && strings.HasPrefix(filepath.Base(path), ".") && path != dir {
			return filepath.SkipDir
		}

		if !info.IsDir() && strings.HasSuffix(path, ".crl") {
			files = append(files, path)
		}

		// Don't recurse too deep
		if info.IsDir() && strings.Count(path, string(os.PathSeparator))-strings.Count(dir, string(os.PathSeparator)) > 2 {
			return filepath.SkipDir
		}

		return nil
	})

	return files, err
}

// findBifrostPackages finds all bifrost package directories (pattern: package/version)
func findBifrostPackages(basePath string) ([]string, error) {
	var packages []string

	entries, err := os.ReadDir(basePath)
	if err != nil {
		return nil, err
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		packagePath := filepath.Join(basePath, entry.Name())
		versions, err := os.ReadDir(packagePath)
		if err != nil {
			continue
		}

		for _, version := range versions {
			if version.IsDir() {
				versionPath := filepath.Join(packagePath, version.Name())
				// Check if it has src directory
				if _, err := os.Stat(filepath.Join(versionPath, "src")); err == nil {
					packages = append(packages, versionPath)
				}
			}
		}
	}

	return packages, nil
}

func evalGlobalStatement(
	node *ast.GlobalStatement,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	// Mark each variable name as global in the current environment
	for _, name := range node.Names {
		env.MarkGlobal(name.Value)
	}
	return object.NONE
}

func evalUnpackStatement(
	node *ast.UnpackStatement,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	// Evaluate the value being unpacked
	val := Eval(node.Value, env, ctx)
	if isError(val) {
		return val
	}

	// Handle different types of unpacking
	switch value := val.(type) {
	case *object.Instance:
		// Handle instances of Array, Tuple, Map grimoires
		switch value.Grimoire.Name {
		case "Array":
			// Extract the internal array from the instance
			if elements, ok := value.Env.Get("elements"); ok {
				if arr, ok := elements.(*object.Array); ok {
					return unpackArray(node.Variables, arr, env, ctx, node)
				}
			}
		case "Tuple":
			// Extract the internal tuple from the instance
			if elements, ok := value.Env.Get("elements"); ok {
				if tup, ok := elements.(*object.Tuple); ok {
					return unpackTuple(node.Variables, tup, env, ctx, node)
				}
			}
		case "Map", "Dict":
			// Extract the internal hash from the instance
			if pairs, ok := value.Env.Get("pairs"); ok {
				if hash, ok := pairs.(*object.Hash); ok {
					return unpackMap(node.Variables, hash, env, ctx, node)
				}
			}
		}
		return newErrorWithTrace(
			fmt.Sprintf("cannot unpack instance of %s", value.Grimoire.Name),
			node,
			ctx,
		)
	case *object.Array:
		return unpackArray(node.Variables, value, env, ctx, node)
	case *object.Tuple:
		return unpackTuple(node.Variables, value, env, ctx, node)
	case *object.Hash:
		return unpackMap(node.Variables, value, env, ctx, node)
	default:
		return newErrorWithTrace(
			fmt.Sprintf("cannot unpack object of type %T", val),
			node,
			ctx,
		)
	}
}

func unpackArray(
	variables []ast.Expression,
	arr *object.Array,
	env *object.Environment,
	ctx *CallContext,
	node ast.Node,
) object.Object {
	if len(variables) == 2 {
		// Check if all elements are tuples - if so, this is pairs() unpacking
		allTuples := len(arr.Elements) == 0 // Empty array counts as "all tuples"
		if !allTuples && len(arr.Elements) > 0 {
			allTuples = true
			for _, elem := range arr.Elements {
				if _, ok := elem.(*object.Tuple); !ok {
					allTuples = false
					break
				}
			}
		}

		if allTuples {
			// Special case: k, v = pairs(map) - extract keys and values from tuples
			keys := &object.Array{Elements: []object.Object{}}
			values := &object.Array{Elements: []object.Object{}}

			for _, elem := range arr.Elements {
				if tuple, ok := elem.(*object.Tuple); ok && len(tuple.Elements) == 2 {
					keys.Elements = append(keys.Elements, tuple.Elements[0])
					values.Elements = append(values.Elements, tuple.Elements[1])
				}
			}

			// Assign to variables
			if ident, ok := variables[0].(*ast.Identifier); ok {
				env.Set(ident.Value, keys)
			}
			if ident, ok := variables[1].(*ast.Identifier); ok {
				env.Set(ident.Value, values)
			}

			return object.NONE
		}

		// Only apply index unpacking if we have more than 2 elements
		if len(arr.Elements) > 2 {
			// Special case: k, v <- [10, 20, 30]
			// k gets indices [0, 1, 2], v gets values [10, 20, 30]

			// Create indices array
			indices := &object.Array{Elements: []object.Object{}}
			for i := range arr.Elements {
				indices.Elements = append(indices.Elements, object.NewInteger(int64(i)))
			}

			// Assign to variables
			if ident, ok := variables[0].(*ast.Identifier); ok {
				env.Set(ident.Value, indices)
			}
			if ident, ok := variables[1].(*ast.Identifier); ok {
				env.Set(ident.Value, arr)
			}

			return object.NONE
		}
	}

	// Regular unpacking: a, b, c <- [1, 2, 3]
	if len(variables) != len(arr.Elements) {
		return newErrorWithTrace(
			"cannot unpack %d values into %d variables",
			node, ctx, len(arr.Elements), len(variables))
	}

	for i, variable := range variables {
		if ident, ok := variable.(*ast.Identifier); ok {
			env.Set(ident.Value, arr.Elements[i])
		}
	}

	return object.NONE
}

func unpackTuple(
	variables []ast.Expression,
	tuple *object.Tuple,
	env *object.Environment,
	ctx *CallContext,
	node ast.Node,
) object.Object {
	// Regular unpacking
	if len(variables) != len(tuple.Elements) {
		return newErrorWithTrace(
			"cannot unpack %d values into %d variables",
			node, ctx, len(tuple.Elements), len(variables))
	}

	for i, variable := range variables {
		if ident, ok := variable.(*ast.Identifier); ok {
			env.Set(ident.Value, tuple.Elements[i])
		}
	}

	return object.NONE
}

func unpackMap(
	variables []ast.Expression,
	hash *object.Hash,
	env *object.Environment,
	ctx *CallContext,
	node ast.Node,
) object.Object {
	if len(variables) != 2 {
		return newErrorWithTrace(
			"map unpacking requires exactly 2 variables (keys, values)",
			node, ctx)
	}

	// Extract keys and values
	keys := &object.Array{Elements: []object.Object{}}
	values := &object.Array{Elements: []object.Object{}}

	for _, pair := range hash.OrderedPairs() {
		keys.Elements = append(keys.Elements, pair.Key)
		values.Elements = append(values.Elements, pair.Value)
	}

	// Assign to variables
	if ident, ok := variables[0].(*ast.Identifier); ok {
		env.Set(ident.Value, keys)
	}
	if ident, ok := variables[1].(*ast.Identifier); ok {
		env.Set(ident.Value, values)
	}

	return object.NONE
}

// Type checking helper functions
func getTypeString(expr ast.Expression) string {
	if ident, ok := expr.(*ast.Identifier); ok {
		return ident.Value
	}
	return "Unknown"
}

// getConversionHint returns a conversion suggestion for type mismatches
func getConversionHint(fromType, toType object.ObjectType) string {
	// Handle common type conversions
	switch {
	// String to numeric
	case fromType == object.STRING_OBJ && toType == object.INTEGER_OBJ:
		return "Use int() to convert STRING to INTEGER"
	case fromType == object.STRING_OBJ && toType == object.FLOAT_OBJ:
		return "Use float() to convert STRING to FLOAT"

	// Numeric to string
	case fromType == object.INTEGER_OBJ && toType == object.STRING_OBJ:
		return "Use str() to convert INTEGER to STRING"
	case fromType == object.FLOAT_OBJ && toType == object.STRING_OBJ:
		return "Use str() to convert FLOAT to STRING"

	// Numeric conversions
	case fromType == object.INTEGER_OBJ && toType == object.FLOAT_OBJ:
		return "Use float() to convert, or numeric operations will auto-promote"
	case fromType == object.FLOAT_OBJ && toType == object.INTEGER_OBJ:
		return "Use int() to convert (truncates decimal part)"

	// Boolean conversions
	case fromType == object.BOOLEAN_OBJ && toType == object.INTEGER_OBJ:
		return "Use int() to convert (True=1, False=0)"
	case fromType == object.BOOLEAN_OBJ && toType == object.STRING_OBJ:
		return "Use str() to convert BOOLEAN to STRING"
	case toType == object.BOOLEAN_OBJ:
		return "Use bool() to convert to BOOLEAN"

	// Collection conversions
	case fromType == object.ARRAY_OBJ && toType == object.TUPLE_OBJ:
		return "Use tuple() to convert ARRAY to TUPLE"
	case fromType == object.TUPLE_OBJ && toType == object.ARRAY_OBJ:
		return "Use list() to convert TUPLE to ARRAY"
	case fromType == object.STRING_OBJ && toType == object.ARRAY_OBJ:
		return "Use list() to convert STRING to character ARRAY"

	default:
		return ""
	}
}

func getObjectTypeString(obj object.Object) string {
	switch o := obj.(type) {
	case *object.Instance:
		if o.Grimoire == nil {
			return "instance"
		}
		return o.Grimoire.Name
	case *object.Integer:
		return "Integer"
	case *object.Float:
		return "Float"
	case *object.String:
		return "String"
	case *object.Boolean:
		return "Boolean"
	case *object.Array:
		return "Array"
	case *object.Hash:
		return "Map"
	case *object.Tuple:
		return "Tuple"
	case *object.Function:
		return "Function"
	case *object.None:
		return "None"
	case *object.Lock:
		return "Lock"
	case *object.Range:
		return "Range"
	case *object.Time:
		return "Time"
	case *object.Duration:
		return "Duration"
	default:
		return string(obj.Type())
	}
}

func isTypeCompatible(expected, actual string) bool {
	// Exact match
	if expected == actual {
		return true
	}

	// Handle type hint aliases (int -> Integer, str -> String, etc.)
	expectedNormalized := normalizeTypeName(expected)
	actualNormalized := normalizeTypeName(actual)

	if expectedNormalized == actualNormalized {
		return true
	}

	// Special cases for numeric types
	if (expectedNormalized == "Integer" && actualNormalized == "Float") ||
		(expectedNormalized == "Float" && actualNormalized == "Integer") {
		return true
	}

	// None can be assigned to any type
	if actualNormalized == "None" {
		return true
	}

	return false
}

// normalizeTypeName converts type hint names to their grimoire equivalents
func normalizeTypeName(typeName string) string {
	switch typeName {
	case "int":
		return "Integer"
	case "str":
		return "String"
	case "float":
		return "Float"
	case "bool":
		return "Boolean"
	case "list":
		return "Array"
	case "dict":
		return "Map"
	default:
		return typeName
	}
}

// Global goroutine manager
var globalGoroutineManager = object.NewGoroutineManager()

func evalDivergeStatement(
	node *ast.DivergeStatement,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	// Create a new goroutine
	goroutine := &object.Goroutine{
		Done:      make(chan bool, 1),
		IsRunning: true,
	}

	// Set name if provided
	if node.Name != nil {
		goroutine.Name = node.Name.Value
		globalGoroutineManager.AddNamedGoroutine(goroutine.Name, goroutine)
	} else {
		globalGoroutineManager.AddAnonymousGoroutine(goroutine)
	}

	// Start the goroutine
	go func() {
		defer func() {
			// Recover from any panic to prevent deadlock
			if r := recover(); r != nil {
				// Convert panic to error and store it
				goroutine.Error = &object.Error{
					Message: fmt.Sprintf("Goroutine panic: %v", r),
				}
			}

			goroutine.MarkDone()
		}()

		// Create a new environment for the goroutine
		goroutineEnv := object.NewEnclosedEnvironment(env)

		// Create a new context for the goroutine
		goroutineCtx := &CallContext{
			FunctionName: "diverge",
			Node:         node.Body,
			Parent:       ctx,
			env:          goroutineEnv,
		}

		// Execute the body
		result := Eval(node.Body, goroutineEnv, goroutineCtx)

		// Store the result or error
		if isError(result) {
			goroutine.Error = result
		} else {
			goroutine.Result = result
		}
	}()

	return goroutine
}

func evalConvergeStatement(
	node *ast.ConvergeStatement,
	env *object.Environment,
	ctx *CallContext,
) object.Object {
	// Wait for every requested goroutine, then report the first failure:
	// an error inside a diverge block must not vanish.
	var firstErr object.Object
	wait := func(g *object.Goroutine) {
		<-g.Done // closed on completion, so waiting twice never blocks
		if firstErr == nil && g.Error != nil {
			firstErr = g.Error
		}
	}

	if len(node.Names) == 0 {
		named := globalGoroutineManager.GetAllNamedGoroutines()
		for _, name := range slices.Sorted(maps.Keys(named)) { // deterministic first error
			wait(named[name])
		}
		for _, g := range globalGoroutineManager.GetAllAnonymousGoroutines() {
			wait(g)
		}
		globalGoroutineManager.ClearAll()
	} else {
		for _, nameExpr := range node.Names {
			nameIdent, ok := nameExpr.(*ast.Identifier)
			if !ok {
				return newClassedError("TypeError", "converge expects goroutine names", node, ctx)
			}
			g, exists := globalGoroutineManager.GetNamedGoroutine(nameIdent.Value)
			if !exists {
				return newClassedError("NameError", "goroutine '%s' not found", node, ctx, nameIdent.Value)
			}
			wait(g)
			globalGoroutineManager.RemoveAndCleanupNamed(nameIdent.Value)
		}
	}
	if firstErr != nil {
		return firstErr
	}
	return object.NONE
}

func isNumeric(obj object.Object) bool {
	t := obj.Type()
	return t == object.INTEGER_OBJ || t == object.FLOAT_OBJ
}

// checkRebindable rejects x += 1 (and x++) when x is visible only from an
// enclosing scope: rebinding it here would quietly create a local copy and
// leave the outer variable untouched.
func checkRebindable(env *object.Environment, name string, node ast.Node, ctx *CallContext) object.Object {
	if _, ok := env.GetLocal(name); ok || env.IsGlobal(name) || env.IsNonlocal(name) {
		return nil
	}
	if _, ok := env.Get(name); ok {
		return newErrorWithTrace(
			"cannot modify '%s' from an enclosing scope; declare it with 'nonlocal %s' or 'global %s'",
			node, ctx, name, name, name)
	}
	return newClassedError("NameError", "undefined variable: %s", node, ctx, name)
}

// isTruthy is the language's single definition of truthiness: False, None,
// zero, and empty strings and containers are false; everything else is true.
func isTruthy(obj object.Object) bool {
	switch obj := obj.(type) {
	case *object.Boolean:
		return obj.Value
	case *object.Integer:
		return obj.Value != 0
	case *object.Float:
		return obj.Value != 0
	case *object.String:
		return len(obj.Value) > 0
	case *object.Array:
		return len(obj.Elements) > 0
	case *object.Tuple:
		return len(obj.Elements) > 0
	case *object.Hash:
		return len(obj.Pairs) > 0
	case *object.Range:
		return obj.Len() > 0
	case *object.None:
		return false
	case *object.Instance:
		if unwrapped := unwrapPrimitive(obj); unwrapped != obj {
			return isTruthy(unwrapped)
		}
		return true
	default:
		return true
	}
}

// hashMethod returns dict methods bound to h: keys, values, items, get, pop,
// update, copy. Order is insertion order throughout.
func hashMethod(h *object.Hash, name string) object.Object {
	arity := func(args []object.Object, lo, hi int) object.Object {
		if len(args) < lo || len(args) > hi {
			if lo == hi {
				return newTypedError("TypeError", "dict.%s() takes %d argument%s, got %d", name, lo, plural(lo), len(args))
			}
			return newTypedError("TypeError", "dict.%s() takes %d to %d arguments, got %d", name, lo, hi, len(args))
		}
		return nil
	}
	key := func(k object.Object) (object.HashKey, object.Object) {
		hk, ok := unwrapPrimitive(k).(object.Hashable)
		if !ok {
			return object.HashKey{}, newTypedError("TypeError", "unhashable type: %s", getObjectTypeString(k))
		}
		return hk.HashKey(), nil
	}
	var fn func(args ...object.Object) object.Object
	switch name {
	case "keys", "values", "items":
		fn = func(args ...object.Object) object.Object {
			if err := arity(args, 0, 0); err != nil {
				return err
			}
			pairs := h.OrderedPairs()
			out := make([]object.Object, len(pairs))
			for i, p := range pairs {
				switch name {
				case "keys":
					out[i] = p.Key
				case "values":
					out[i] = p.Value
				default:
					out[i] = &object.Tuple{Elements: []object.Object{p.Key, p.Value}}
				}
			}
			return &object.Array{Elements: out}
		}
	case "get":
		fn = func(args ...object.Object) object.Object {
			if err := arity(args, 1, 2); err != nil {
				return err
			}
			hk, err := key(args[0])
			if err != nil {
				return err
			}
			if p, ok := h.Pairs[hk]; ok {
				return p.Value
			}
			if len(args) == 2 {
				return args[1]
			}
			return NONE
		}
	case "pop":
		fn = func(args ...object.Object) object.Object {
			if err := arity(args, 1, 2); err != nil {
				return err
			}
			hk, err := key(args[0])
			if err != nil {
				return err
			}
			if p, ok := h.Pairs[hk]; ok {
				h.Delete(hk)
				return p.Value
			}
			if len(args) == 2 {
				return args[1]
			}
			return newTypedError("KeyError", "KeyError: %s", object.Repr(args[0]))
		}
	case "update":
		fn = func(args ...object.Object) object.Object {
			if err := arity(args, 1, 1); err != nil {
				return err
			}
			other, ok := args[0].(*object.Hash)
			if !ok {
				return newTypedError("TypeError", "dict.update() expects a dict, got %s", getObjectTypeString(args[0]))
			}
			for _, p := range other.OrderedPairs() {
				hk, _ := key(p.Key)
				h.Set(hk, p)
			}
			return NONE
		}
	case "copy":
		fn = func(args ...object.Object) object.Object {
			if err := arity(args, 0, 0); err != nil {
				return err
			}
			c := object.NewHash()
			for _, p := range h.OrderedPairs() {
				hk, _ := key(p.Key)
				c.Set(hk, p)
			}
			return c
		}
	default:
		return nil
	}
	return &object.Builtin{Fn: fn}
}

// evalSliceExpression implements x[start:stop:step] for strings (by
// character), arrays and tuples, with Python's rules for omitted, negative
// and out-of-range bounds.
func evalSliceExpression(left, start, end, step object.Object, node ast.Node, ctx *CallContext) object.Object {
	seq := unwrapPrimitive(left)
	var n int
	switch v := seq.(type) {
	case *object.String:
		n = v.Len()
	case *object.Array:
		n = len(v.Elements)
	case *object.Tuple:
		n = len(v.Elements)
	default:
		return newClassedError("TypeError", "'%s' object is not sliceable", node, ctx, getObjectTypeString(left))
	}
	idx, err := sliceIndices(n, start, end, step)
	if err != "" {
		return newErrorWithTrace("%s", node, ctx, err)
	}
	switch v := seq.(type) {
	case *object.String:
		var sb strings.Builder
		for _, i := range idx {
			sb.WriteString(v.CharAt(i))
		}
		result := &object.String{Value: sb.String()}
		if left.Type() == object.INSTANCE_OBJ {
			return wrapPrimitive(result, ctx.env, ctx)
		}
		return result
	case *object.Array:
		return &object.Array{Elements: pick(v.Elements, idx)}
	default:
		return &object.Tuple{Elements: pick(seq.(*object.Tuple).Elements, idx)}
	}
}

func pick(elems []object.Object, idx []int) []object.Object {
	out := make([]object.Object, len(idx))
	for k, i := range idx {
		out[k] = elems[i]
	}
	return out
}

// sliceIndices resolves start:stop:step against a sequence of length n,
// following Python: omitted bounds default by step direction, negative bounds
// count from the end, and out-of-range bounds are clamped.
func sliceIndices(n int, start, end, step object.Object) ([]int, string) {
	bound := func(o object.Object, name string) (int, bool, string) {
		if o == nil {
			return 0, false, ""
		}
		if _, isNone := o.(*object.None); isNone {
			return 0, false, ""
		}
		i, ok := unwrapPrimitive(o).(*object.Integer)
		if !ok {
			return 0, false, fmt.Sprintf("slice %s must be an integer, got %s", name, getObjectTypeString(o))
		}
		return int(i.Value), true, ""
	}
	st, hasStep, err := bound(step, "step")
	if err != "" {
		return nil, err
	}
	if !hasStep {
		st = 1
	}
	if st == 0 {
		return nil, "slice step cannot be zero"
	}
	clamp := func(o object.Object, name string, def int) (int, string) {
		v, ok, err := bound(o, name)
		if err != "" || !ok {
			return def, err
		}
		if v < 0 {
			v += n
		}
		lo, hi := 0, n // forward: [0, n]
		if st < 0 {
			lo, hi = -1, n-1 // backward: [-1, n-1]
		}
		return max(lo, min(v, hi)), ""
	}
	defStart, defStop := 0, n
	if st < 0 {
		defStart, defStop = n-1, -1
	}
	from, err := clamp(start, "start", defStart)
	if err != "" {
		return nil, err
	}
	to, err := clamp(end, "stop", defStop)
	if err != "" {
		return nil, err
	}
	var idx []int
	for i := from; (st > 0 && i < to) || (st < 0 && i > to); i += st {
		idx = append(idx, i)
	}
	return idx, ""
}

// truthReduce implements any() (stopAt true) and all() (stopAt false).
func truthReduce(name string, stopAt bool, args []object.Object) object.Object {
	if len(args) != 1 {
		return newTypedError("TypeError", "%s() takes exactly one argument (%d given)", name, len(args))
	}
	items, ok := iterableItems(args[0])
	if !ok {
		return newTypedError("TypeError", "'%s' object is not iterable", getObjectTypeString(args[0]))
	}
	for _, item := range items {
		if isTruthy(item) == stopAt {
			return nativeBoolToBooleanObject(stopAt)
		}
	}
	return nativeBoolToBooleanObject(!stopAt)
}

// newClassedError is newErrorWithTrace for an error of a known class, so
// ensnare (ClassName) matches it without inspecting the message.
func newClassedError(class, format string, node ast.Node, ctx *CallContext, args ...any) object.Object {
	err := newErrorWithTrace(format, node, ctx, args...)
	if et, ok := err.(*object.ErrorWithTrace); ok {
		et.CustomDetails["errorType"] = &object.String{Value: class}
	}
	return err
}

// assertionError builds the AssertionError a failed check() raises; kv are
// detail name/value pairs shown in the error report.
func assertionError(message string, node ast.Node, ctx *CallContext, kv ...any) object.Object {
	details := map[string]object.Object{"errorType": &object.String{Value: "AssertionError"}}
	for i := 0; i+1 < len(kv); i += 2 {
		details[kv[i].(string)] = kv[i+1].(object.Object)
	}
	return newCustomErrorWithTrace("AssertionError", message, node, ctx, details)
}

// builtinInt implements int(): Python's rules for strings (surrounding whitespace
// allowed), floats (truncated toward zero) and booleans.
func builtinInt(args ...object.Object) object.Object {
	if len(args) != 1 {
		return newTypedError("TypeError", "int() takes exactly one argument (%d given)", len(args))
	}
	switch v := unwrapPrimitive(args[0]).(type) {
	case *object.Integer:
		return v
	case *object.Boolean:
		return boolToInt(v.Value)
	case *object.Float:
		if math.IsNaN(v.Value) {
			return newTypedError("ValueError", "cannot convert float NaN to integer")
		}
		if v.Value >= math.MaxInt64 || v.Value < math.MinInt64 { // also catches ±Inf
			return newTypedError("OverflowError", "integer overflow: %s does not fit in an integer", object.Repr(v))
		}
		return object.NewInteger(int64(v.Value))
	case *object.String:
		n, err := strconv.ParseInt(strings.TrimSpace(v.Value), 10, 64)
		if errors.Is(err, strconv.ErrRange) {
			return newTypedError("OverflowError", "integer overflow: %s does not fit in an integer", object.Repr(v))
		}
		if err != nil {
			return newTypedError("ValueError", "invalid literal for int() with base 10: %s", object.Repr(v))
		}
		return object.NewInteger(n)
	}
	return newTypedError("TypeError", "int() argument must be a string or a number, not '%s'", getObjectTypeString(args[0]))
}

// builtinFloat implements float() with Python's rules: whitespace allowed, "inf"
// and "nan" accepted, out-of-range literals become infinity.
func builtinFloat(args ...object.Object) object.Object {
	if len(args) != 1 {
		return newTypedError("TypeError", "float() takes exactly one argument (%d given)", len(args))
	}
	switch v := unwrapPrimitive(args[0]).(type) {
	case *object.Float:
		return v
	case *object.Integer:
		return &object.Float{Value: float64(v.Value)}
	case *object.Boolean:
		return &object.Float{Value: float64(boolToInt(v.Value).Value)}
	case *object.String:
		f, err := strconv.ParseFloat(strings.TrimSpace(v.Value), 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return newTypedError("ValueError", "could not convert string to float: %s", object.Repr(v))
		}
		return &object.Float{Value: f}
	}
	return newTypedError("TypeError", "float() argument must be a string or a number, not '%s'", getObjectTypeString(args[0]))
}

func boolToInt(b bool) *object.Integer {
	if b {
		return object.NewInteger(1)
	}
	return object.NewInteger(0)
}

// maxRepeatSize caps seq * n (bytes for strings, elements otherwise): past it
// the program is asking for gigabytes, so it gets an error, not an OOM kill.
const maxRepeatSize = 1 << 28

// repeatSequence implements seq * n and n * seq for strings, arrays and
// tuples. A count below one gives an empty sequence, as in Python.
func repeatSequence(seq object.Object, n int64, node ast.Node, ctx *CallContext, env *object.Environment) object.Object {
	n = max(n, 0)
	var size int64
	switch s := seq.(type) {
	case *object.String:
		size = int64(len(s.Value))
	case *object.Array:
		size = int64(len(s.Elements))
	case *object.Tuple:
		size = int64(len(s.Elements))
	}
	if size > 0 && n > maxRepeatSize/size {
		return newClassedError("OverflowError", "repeated sequence would have %d x %d items, more than the limit of %d",
			node, ctx, size, n, int64(maxRepeatSize))
	}
	switch s := seq.(type) {
	case *object.String:
		return wrapPrimitive(&object.String{Value: strings.Repeat(s.Value, int(n))}, env, ctx)
	case *object.Array:
		return &object.Array{Elements: slices.Repeat(s.Elements, int(n))}
	default:
		return &object.Tuple{Elements: slices.Repeat(seq.(*object.Tuple).Elements, int(n))}
	}
}

// blockContexts name the contexts that blocks push. They are not function
// activations, so tracebacks leave them out.
var blockContexts = map[string]bool{
	"attempt": true, "ensnare": true, "resolve": true, "autoclose": true, "case": true, "default_case": true,
	"if_block": true, "otherwise_block": true, "else_block": true, "while_loop": true, "for_loop": true,
	"import_search": true,
}

// traceback lists the active functions, innermost first, each at the line it
// is executing, as Python prints them: the innermost at the error, each
// caller at the call it is waiting on.
func traceback(at object.SourcePosition, ctx *CallContext) []object.StackTraceEntry {
	var stack []object.StackTraceEntry
	known := true // whether at is the current line of the next activation
	for c := ctx; c != nil; c = c.Parent {
		switch {
		case c.Node == nil || blockContexts[c.FunctionName]:
			continue
		case c.callSite:
			at, known = getSourcePosition(c.Node), true
			continue
		}
		pos := at
		if !known {
			pos = getSourcePosition(c.Node)
		}
		if pos.Filename == "unknown" || pos.Filename == "" {
			pos.Filename = c.SourceFile // a line without a file still belongs to this one
		}
		stack = append(stack, object.StackTraceEntry{FunctionName: c.FunctionName, Position: pos})
		known = false
	}
	return stack
}
