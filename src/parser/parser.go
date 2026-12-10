package parser

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/javanhut/TheCarrionLanguage/src/ast"
	"github.com/javanhut/TheCarrionLanguage/src/lexer"
	"github.com/javanhut/TheCarrionLanguage/src/token"
)

// Precedence, lowest to highest. Mirrors Python's table.
const (
	_ int = iota
	LOWEST
	ASSIGN
	TERNARY // a if cond else b
	LOGICAL_OR
	LOGICAL_AND
	LOGICAL_NOT
	COMPARE // == != < > <= >= in, not in
	BIT_OR
	BIT_XOR
	BIT_AND
	SHIFT
	SUM
	PRODUCT
	PREFIX // unary - ~ !
	POWER  // ** (right-associative, binds tighter than unary minus on its left)
	CALL
	POSTFIX
	INDEX
)

var precedences = map[token.TokenType]int{
	token.ASSIGN:          ASSIGN,
	token.INCREMENT:       ASSIGN,
	token.DECREMENT:       ASSIGN,
	token.MULTASSGN:       ASSIGN,
	token.DIVASSGN:        ASSIGN,
	token.UNPACK:          ASSIGN,
	token.INTDIVASSGN:     ASSIGN,
	token.MODASSGN:        ASSIGN,
	token.POWASSGN:        ASSIGN,
	token.IF:              TERNARY,
	token.OR:              LOGICAL_OR,
	token.AND:             LOGICAL_AND,
	token.EQ:              COMPARE,
	token.NOT_EQ:          COMPARE,
	token.LT:              COMPARE,
	token.GT:              COMPARE,
	token.LE:              COMPARE,
	token.GE:              COMPARE,
	token.IN:              COMPARE,
	token.NOT_IN:          COMPARE,
	token.PIPE:            BIT_OR,
	token.XOR:             BIT_XOR,
	token.AMPERSAND:       BIT_AND,
	token.LSHIFT:          SHIFT,
	token.RSHIFT:          SHIFT,
	token.PLUS:            SUM,
	token.MINUS:           SUM,
	token.ASTERISK:        PRODUCT,
	token.SLASH:           PRODUCT,
	token.INTDIV:          PRODUCT,
	token.MOD:             PRODUCT,
	token.EXPONENT:        POWER,
	token.LPAREN:          CALL,
	token.DOT:             CALL,
	token.PLUS_INCREMENT:  POSTFIX,
	token.MINUS_DECREMENT: POSTFIX,
	token.LBRACK:          INDEX,
}

type (
	prefixParseFn  func() ast.Expression
	infixParseFn   func(ast.Expression) ast.Expression
	postfixParseFn func(ast.Expression) ast.Expression
)

type Parser struct {
	l                 *lexer.Lexer
	currToken         token.Token
	peekToken         token.Token
	errors            []string
	contextStack      []string
	indentStack       []int
	parsingParameters bool
	inTypeHintContext bool
	prefixParseFns    map[token.TokenType]prefixParseFn
	infixParseFns     map[token.TokenType]infixParseFn
	postfixParseFns   map[token.TokenType]postfixParseFn
	statementParseFns map[token.TokenType]func() ast.Statement
	controlStack      []struct {
		Type        string
		IndentLevel int
		HasElse     bool
		Token       token.Token
	}
}

func (p *Parser) isInsideGrimoire() bool {
	if len(p.contextStack) == 0 {
		return false
	}
	return p.contextStack[len(p.contextStack)-1] == "grim"
}

func New(l *lexer.Lexer) *Parser {
	p := &Parser{
		l:            l,
		errors:       []string{},
		contextStack: []string{},
		indentStack:  []int{0},
		controlStack: []struct {
			Type        string
			IndentLevel int
			HasElse     bool
			Token       token.Token
		}{},
	}
	p.nextToken()
	p.nextToken()

	p.prefixParseFns = make(map[token.TokenType]prefixParseFn)
	p.infixParseFns = make(map[token.TokenType]infixParseFn)
	p.postfixParseFns = make(map[token.TokenType]postfixParseFn)
	p.statementParseFns = make(map[token.TokenType]func() ast.Statement)

	p.registerPrefix(token.IDENT, p.parseIdentifier)
	p.registerPrefix(token.INT, p.parseIntegerLiteral)
	p.registerPrefix(token.FLOAT, p.parseFloatLiteral)
	p.registerPrefix(token.MINUS, p.parsePrefixExpression)
	p.registerPrefix(token.BANG, p.parsePrefixExpression)
	p.registerPrefix(token.NOT, p.parsePrefixExpression)
	p.registerPrefix(token.PLUS_INCREMENT, p.parsePrefixExpression)
	p.registerPrefix(token.MINUS_DECREMENT, p.parsePrefixExpression)
	p.registerPrefix(token.CASE, func() ast.Expression { return nil })
	p.registerPrefix(token.TRUE, p.parseBoolean)
	p.registerPrefix(token.FALSE, p.parseBoolean)
	p.registerPrefix(token.COLON, func() ast.Expression { return nil })
	p.registerPrefix(token.TILDE, p.parsePrefixExpression)
	p.registerPrefix(token.UNDERSCORE, func() ast.Expression { return nil })
	p.registerPrefix(token.STRING, p.parseStringLiteral)
	p.registerPrefix(token.LBRACK, p.parseArrayLiteral)
	p.registerPrefix(token.LBRACE, p.parseHashLiteral)
	p.registerPrefix(token.NONE, p.parseNoneLiteral)
	p.registerPrefix(token.NEWLINE, func() ast.Expression { return nil })
	p.registerPrefix(token.INDENT, func() ast.Expression { return nil })
	p.registerPrefix(token.DEDENT, func() ast.Expression { return nil })
	p.registerPrefix(token.EOF, func() ast.Expression { return nil })
	p.registerPrefix(token.INDENT_ERROR, func() ast.Expression { return nil })
	p.registerPrefix(token.ILLEGAL, func() ast.Expression {
		p.addErrorWithToken(fmt.Sprintf("illegal token: %s", p.currToken.Literal), p.currToken)
		return nil
	})
	// OTHERWISE is handled as part of if-statement parsing, not as a prefix expression
	p.registerPrefix(token.ENSNARE, func() ast.Expression { return nil })
	p.registerPrefix(token.AS, func() ast.Expression { return nil })
	p.registerPrefix(token.AT, func() ast.Expression { return nil })
	p.registerPrefix(token.ARCANESPELL, func() ast.Expression { return nil })
	p.registerPrefix(token.LPAREN, p.parseParenExpression)
	p.registerPrefix(token.SPELL, p.parseFunctionLiteral)
	p.registerPrefix(token.SELF, p.parseSelf)
	p.registerPrefix(token.SUPER, p.parseSuperExpression)
	p.registerPrefix(token.FSTRING, p.parseFStringLiteral)
	p.registerPrefix(token.INTERP, p.parseStringInterpolationLiteral)
	p.registerPrefix(token.DOCSTRING, p.parseDocStringLiteral)
	p.registerPrefix(token.INIT, func() ast.Expression {
		return &ast.Identifier{
			Token: token.Token{Type: token.INIT, Literal: "init"},
			Value: "init",
		}
	})

	p.registerInfix(token.PLUS, p.parseInfixExpression)
	p.registerInfix(token.MINUS, p.parseInfixExpression)
	p.registerInfix(token.SLASH, p.parseInfixExpression)
	p.registerInfix(token.INTDIV, p.parseInfixExpression)
	p.registerInfix(token.ASTERISK, p.parseInfixExpression)
	p.registerInfix(token.MOD, p.parseInfixExpression)
	p.registerInfix(token.EXPONENT, p.parseInfixExpression)
	p.registerInfix(token.EQ, p.parseInfixExpression)
	p.registerInfix(token.NOT_EQ, p.parseInfixExpression)
	p.registerInfix(token.LT, p.parseInfixExpression)
	p.registerInfix(token.GT, p.parseInfixExpression)
	p.registerInfix(token.LE, p.parseInfixExpression)
	p.registerInfix(token.GE, p.parseInfixExpression)
	p.registerInfix(token.LPAREN, p.parseCallExpression)
	p.registerInfix(token.OR, p.parseInfixExpression)
	p.registerInfix(token.AND, p.parseInfixExpression)
	p.registerInfix(token.INCREMENT, p.parseInfixExpression)
	p.registerInfix(token.DECREMENT, p.parseInfixExpression)
	p.registerInfix(token.MULTASSGN, p.parseInfixExpression)
	p.registerInfix(token.INTDIVASSGN, p.parseInfixExpression)
	p.registerInfix(token.MODASSGN, p.parseInfixExpression)
	p.registerInfix(token.POWASSGN, p.parseInfixExpression)
	p.registerInfix(token.IF, p.parseConditionalExpression)
	p.registerInfix(token.DIVASSGN, p.parseInfixExpression)
	p.registerInfix(token.LBRACK, p.parseIndexExpression)
	p.registerInfix(token.DOT, p.parseDotExpression)
	p.registerInfix(token.COMMA, p.parseCommaExpression)
	p.registerInfix(token.LSHIFT, p.parseInfixExpression)
	p.registerInfix(token.RSHIFT, p.parseInfixExpression)
	p.registerInfix(token.AMPERSAND, p.parseInfixExpression)
	p.registerInfix(token.XOR, p.parseInfixExpression)
	p.registerInfix(token.PIPE, p.parseInfixExpression)
	p.registerInfix(token.IN, p.parseInfixExpression)
	p.registerInfix(token.NOT_IN, p.parseInfixExpression)

	p.registerPostfix(token.PLUS_INCREMENT, p.parsePostfixExpression)
	p.registerPostfix(token.MINUS_DECREMENT, p.parsePostfixExpression)

	p.registerStatement(token.RETURN, p.parseReturnStatement)
	p.registerStatement(token.IF, p.parseIfStatement)
	p.registerStatement(token.FOR, p.parseForStatement)
	p.registerStatement(token.SPELL, p.parseFunctionDefinition)
	p.registerStatement(token.IMPORT, p.parseImportStatement)
	p.registerStatement(token.MATCH, p.parseMatchStatement)
	p.registerStatement(token.ATTEMPT, p.parseAttemptStatement)
	p.registerStatement(token.RESOLVE, p.parseResolveStatement)
	p.registerStatement(token.ENSNARE, p.parseEnsnareStatement)
	p.registerStatement(token.RAISE, p.parseRaiseStatement)
	p.registerStatement(token.ARCANE, p.parseArcaneGrimoire)
	p.registerStatement(token.IGNORE, p.parseIgnoreStatement)
	p.registerStatement(token.STOP, p.parseStopStatement)
	p.registerStatement(token.SKIP, p.parseSkipStatement)
	p.registerStatement(token.DIVERGE, p.parseDivergeStatement)
	p.registerStatement(token.CONVERGE, p.parseConvergeStatement)
	p.registerStatement(token.CHECK, p.parseCheckStatement)
	p.registerStatement(token.GLOBAL, p.parseGlobalStatement)
	p.registerStatement(token.AUTOCLOSE, p.parseWithStatement)

	return p
}

func tokenFromExpression(expr ast.Expression) token.Token {
	switch node := expr.(type) {
	case *ast.Identifier:
		return node.Token
	case *ast.IntegerLiteral:
		return node.Token
	case *ast.StringLiteral:
		return node.Token
	case *ast.FloatLiteral:
		return node.Token
	case *ast.DotExpression:
		return node.Token
	default:
		return token.Token{Type: token.ILLEGAL, Literal: ""}
	}
}

func (p *Parser) parseExpressionTuple(firstExpr ast.Expression, isLHS bool) ast.Expression {
	if firstExpr == nil {
		if isLHS {
			p.addError("expected assignable expression")
		} else {
			p.addError("expected expression")
		}
		return nil
	}

	if !p.peekTokenIs(token.COMMA) {
		return firstExpr
	}

	var expressions []ast.Expression
	expressions = append(expressions, firstExpr)

	errorPrefix := "expected expression after comma in assignment"
	if isLHS {
		errorPrefix = "expected assignable expression after comma in assignment"
	}

	for p.peekTokenIs(token.COMMA) {
		p.nextToken()
		for p.currToken.Type == token.COMMA {
			p.nextToken()
		}

		if p.isAtEnd() || !p.canStartExpression(p.currToken.Type) {
			p.errors = append(p.errors, "unexpected trailing comma in assignment")
			return nil
		}

		nextExpr := p.parseExpression(LOWEST)
		if nextExpr == nil {
			p.errors = append(p.errors, errorPrefix)
			return nil
		}
		expressions = append(expressions, nextExpr)
	}

	if len(expressions) == 1 && !isLHS {
		return expressions[0]
	}

	return &ast.TupleLiteral{
		Token:    tokenFromExpression(expressions[0]),
		Elements: expressions,
	}
}

func (p *Parser) parseAssignmentLHS() ast.Expression {
	expr := p.parseExpression(LOWEST)
	return p.parseExpressionTuple(expr, true)
}

func (p *Parser) parseAssignmentRHS() ast.Expression {
	exp := p.parseExpression(LOWEST)
	return p.parseExpressionTuple(exp, false)
}

func (p *Parser) isAtEnd() bool {
	return p.currToken.Type == token.EOF
}

func (p *Parser) canStartExpression(tokenType token.TokenType) bool {
	switch tokenType {
	case token.IDENT, token.INT, token.FLOAT, token.STRING, token.TRUE, token.FALSE, token.NONE,
		token.LPAREN, token.LBRACK, token.LBRACE, token.SPELL, token.IF, token.SELF:
		return true
	default:
		return false
	}
}

func (p *Parser) parseCommaExpression(left ast.Expression) ast.Expression {
	var elements []ast.Expression
	if tuple, ok := left.(*ast.TupleLiteral); ok {
		elements = tuple.Elements
	} else {
		elements = append(elements, left)
	}

	p.nextToken()

	right := p.parseExpression(LOWEST)
	if right != nil {
		elements = append(elements, right)
	}

	return &ast.TupleLiteral{
		Token:    p.currToken,
		Elements: elements,
	}
}

func (p *Parser) parseStopStatement() ast.Statement {
	return &ast.StopStatement{Token: p.currToken}
}

func (p *Parser) parseSkipStatement() ast.Statement {
	return &ast.SkipStatement{Token: p.currToken}
}

func (p *Parser) parseDivergeStatement() ast.Statement {
	currentIndent := p.getCurrentIndent()
	p.controlStack = append(p.controlStack, struct {
		Type        string
		IndentLevel int
		HasElse     bool
		Token       token.Token
	}{
		Type:        "diverge",
		IndentLevel: currentIndent,
		HasElse:     false,
		Token:       p.currToken,
	})

	stmt := &ast.DivergeStatement{Token: p.currToken}

	// Check if there's an optional name
	if p.peekTokenIs(token.IDENT) {
		p.nextToken()
		stmt.Name = &ast.Identifier{Token: p.currToken, Value: p.currToken.Literal}
	}

	// Expect colon
	if !p.expectPeek(token.COLON) {
		return nil
	}

	// Skip newlines after colon
	for p.peekTokenIs(token.NEWLINE) {
		p.nextToken()
	}

	// Handle indentation and parse body
	if p.peekTokenIs(token.INDENT) {
		p.nextToken() // Move to INDENT token
		p.nextToken() // Move past INDENT to first statement token
		stmt.Body = p.parseBlockStatement()
	} else {
		stmt.Body = p.parseBlockStatement()
	}

	// Pop control stack
	if len(p.controlStack) > 0 {
		p.controlStack = p.controlStack[:len(p.controlStack)-1]
	}

	return stmt
}

func (p *Parser) parseConvergeStatement() ast.Statement {
	stmt := &ast.ConvergeStatement{Token: p.currToken}

	// Check if there are names to wait for
	if p.peekTokenIs(token.IDENT) {
		p.nextToken()
		stmt.Names = append(stmt.Names, &ast.Identifier{Token: p.currToken, Value: p.currToken.Literal})

		// Parse additional names separated by commas
		for p.peekTokenIs(token.COMMA) {
			p.nextToken() // consume comma
			if !p.expectPeek(token.IDENT) {
				return nil
			}
			stmt.Names = append(stmt.Names, &ast.Identifier{Token: p.currToken, Value: p.currToken.Literal})
		}
	}

	// Check for optional timeout keyword
	if p.peekTokenIs(token.IDENT) && p.peekToken.Literal == "timeout" {
		p.nextToken() // consume "timeout" identifier

		// Parse the timeout value expression
		if !p.expectPeek(token.INT) {
			return nil
		}

		// Convert string to int64
		timeoutValue, err := strconv.ParseInt(p.currToken.Literal, 0, 64)
		if err != nil {
			return nil
		}

		stmt.Timeout = &ast.IntegerLiteral{Token: p.currToken, Value: timeoutValue}
	}

	return stmt
}

func (p *Parser) parseCheckStatement() ast.Statement {
	stmt := &ast.CheckStatement{Token: p.currToken}

	if !p.expectPeek(token.LPAREN) {
		return nil
	}

	p.nextToken()
	stmt.Condition = p.parseExpression(LOWEST)
	if stmt.Condition == nil {
		p.addError("expected condition expression in check statement")
		return nil
	}

	if p.peekTokenIs(token.COMMA) {
		p.nextToken()
		p.nextToken()
		stmt.Message = p.parseExpression(LOWEST)

		if !p.expectPeek(token.RPAREN) {
			return nil
		}
	} else {
		if !p.expectPeek(token.RPAREN) {
			return nil
		}
	}

	return stmt
}

func (p *Parser) parseDocStringLiteral() ast.Expression {
	return &ast.StringLiteral{
		Token: p.currToken,
		Value: p.currToken.Literal,
	}
}

func (p *Parser) parseFStringLiteral() ast.Expression {
	raw := p.currToken.Literal

	fslit := &ast.FStringLiteral{
		Token: p.currToken,
		Parts: []ast.FStringPart{},
	}

	var builder strings.Builder
	i := 0
	for i < len(raw) {
		ch := raw[i]

		if ch == '{' {
			if builder.Len() > 0 {
				fslit.Parts = append(fslit.Parts, &ast.FStringText{Value: builder.String()})
				builder.Reset()
			}

			end := findMatchingBrace(raw, i+1)
			if end < 0 {
				p.errors = append(p.errors, "Unclosed brace in f-string")
				return fslit
			}
			exprStr := raw[i+1 : end]

			expr := p.parseFStringExpression(exprStr)
			fslit.Parts = append(fslit.Parts, &ast.FStringExpr{Expr: expr})

			i = end + 1
		} else {
			builder.WriteByte(ch)
			i++
		}
	}

	if builder.Len() > 0 {
		fslit.Parts = append(fslit.Parts, &ast.FStringText{Value: builder.String()})
	}

	return fslit
}

func findMatchingBrace(s string, start int) int {
	for i := start; i < len(s); i++ {
		if s[i] == '}' {
			return i
		}
	}
	return -1
}

func (p *Parser) parseFStringExpression(exprStr string) ast.Expression {
	l := lexer.New(exprStr)
	subParser := New(l)

	program := subParser.ParseProgram()

	if len(subParser.Errors()) > 0 {
		p.errors = append(p.errors, "error parsing f-string expression: "+subParser.Errors()[0])
		return nil
	}

	if len(program.Statements) == 1 {
		if es, ok := program.Statements[0].(*ast.ExpressionStatement); ok {
			return es.Expression
		}
	}

	p.errors = append(p.errors, "invalid f-string expression")
	return nil
}

func (p *Parser) parseSuperExpression() ast.Expression {
	return &ast.Identifier{
		Token: p.currToken,
		Value: "super",
	}
}

func (p *Parser) parseIgnoreStatement() ast.Statement {
	return &ast.IgnoreStatement{Token: p.currToken}
}

func (p *Parser) parseArcaneGrimoire() ast.Statement {
	stmt := &ast.ArcaneGrimoire{Token: p.currToken}

	if !p.expectPeek(token.GRIMOIRE) {
		return nil
	}
	if !p.expectPeek(token.IDENT) {
		return nil
	}
	stmt.Name = &ast.Identifier{Token: p.currToken, Value: p.currToken.Literal}

	if !p.expectPeek(token.COLON) {
		return nil
	}

	p.skipNewlines()
	if p.peekTokenIs(token.INDENT) {
		p.nextToken()
	}

	stmt.Methods = []*ast.ArcaneSpell{}

	for p.peekTokenIs(token.AT) {
		method := p.parseArcaneMethod()
		if method != nil {
			stmt.Methods = append(stmt.Methods, method)
		}

		p.skipNewlines()
	}

	return stmt
}

func (p *Parser) parseArcaneMethod() *ast.ArcaneSpell {
	p.nextToken()
	if !p.expectPeek(token.ARCANESPELL) {
		p.errors = append(p.errors, "expected 'arcanespell' after '@'")
		return nil
	}
	if p.currToken.Literal != "arcanespell" {
		p.errors = append(p.errors, "expected 'arcanespell' after '@', got "+p.currToken.Literal)
		return nil
	}

	for p.peekTokenIs(token.NEWLINE) {
		p.nextToken()
	}

	if !p.peekTokenIs(token.SPELL) && !p.peekTokenIs(token.INIT) {
		p.errors = append(p.errors, "expected 'spell' or 'init' after '@arcanespell'")
		return nil
	}
	p.nextToken()

	arcMethod := &ast.ArcaneSpell{Token: p.currToken}
	if p.currToken.Type == token.SPELL {
		if !p.expectPeek(token.IDENT) {
			p.errors = append(p.errors, "expected method name after 'spell'")
			return nil
		}
		arcMethod.Name = &ast.Identifier{Token: p.currToken, Value: p.currToken.Literal}
	} else if p.currToken.Type == token.INIT {
		arcMethod.Name = &ast.Identifier{Token: p.currToken, Value: "init"}
	}

	if p.peekTokenIs(token.LPAREN) {
		p.nextToken()
		arcMethod.Parameters = p.parseFunctionParameters()
	}

	if p.peekTokenIs(token.COLON) {
		p.nextToken()
	}

	return arcMethod
}

func (p *Parser) parseRaiseStatement() ast.Statement {
	stmt := &ast.RaiseStatement{Token: p.currToken}

	p.nextToken()
	stmt.Error = p.parseExpression(LOWEST)

	if p.peekTokenIs(token.NEWLINE) || p.peekTokenIs(token.SEMICOLON) {
		p.nextToken()
	}

	return stmt
}

// parseAttemptStatement parses an attempt block with ensnare and resolve clauses
func (p *Parser) parseAttemptStatement() ast.Statement {
	stmt := &ast.AttemptStatement{Token: p.currToken}

	currentIndent := p.getCurrentIndent()
	p.controlStack = append(p.controlStack, struct {
		Type        string
		IndentLevel int
		HasElse     bool
		Token       token.Token
	}{
		Type:        "attempt",
		IndentLevel: currentIndent,
		HasElse:     false,
		Token:       p.currToken,
	})

	// Expect ':' after 'attempt'
	if !p.expectPeek(token.COLON) {
		return nil
	}

	// Parse the try block body
	if p.peekTokenIs(token.NEWLINE) {
		p.nextToken()
		if p.peekTokenIs(token.INDENT) {
			p.nextToken() // Move to INDENT token
			p.nextToken() // Move past INDENT to first statement token
			stmt.TryBlock = p.parseBlockStatement()
		} else {
			stmt.TryBlock = &ast.BlockStatement{
				Token:      p.currToken,
				Statements: []ast.Statement{p.parseStatement()},
			}
		}
	} else {
		p.nextToken()
		stmt.TryBlock = &ast.BlockStatement{
			Token:      p.currToken,
			Statements: []ast.Statement{p.parseStatement()},
		}
	}

	// Parse ensnare clauses
	stmt.EnsnareClauses = []*ast.EnsnareClause{}
	for p.peekTokenIs(token.ENSNARE) {
		p.nextToken() // ENSNARE
		clause := &ast.EnsnareClause{Token: p.currToken}

		// Optional error type: "ensnare (ValueError)" or "ensnare ValueError"
		if p.peekTokenIs(token.LPAREN) {
			p.nextToken() // consume '('
			p.nextToken() // move to the content
			clause.Condition = p.parseExpression(LOWEST)
			if !p.expectPeek(token.RPAREN) {
				return nil
			}
		} else if !p.peekTokenIs(token.COLON) && !p.peekTokenIs(token.AS) {
			p.nextToken()
			clause.Condition = p.parseExpression(LOWEST)
		}

		// Optional binding: "ensnare ValueError as err" / "ensnare as err"
		if p.peekTokenIs(token.AS) {
			p.nextToken()
			if !p.expectPeek(token.IDENT) {
				return nil
			}
			clause.Alias = &ast.Identifier{Token: p.currToken, Value: p.currToken.Literal}
		}

		// Expect ':'
		if !p.expectPeek(token.COLON) {
			return nil
		}

		// Parse ensnare body
		if p.peekTokenIs(token.NEWLINE) {
			p.nextToken()
			if p.peekTokenIs(token.INDENT) {
				p.nextToken() // Move to INDENT token
				p.nextToken() // Move past INDENT to first statement token
				clause.Consequence = p.parseBlockStatement()
			} else {
				clause.Consequence = &ast.BlockStatement{
					Token:      p.currToken,
					Statements: []ast.Statement{p.parseStatement()},
				}
			}
		} else {
			p.nextToken()
			clause.Consequence = &ast.BlockStatement{
				Token:      p.currToken,
				Statements: []ast.Statement{p.parseStatement()},
			}
		}

		stmt.EnsnareClauses = append(stmt.EnsnareClauses, clause)
	}

	// Parse resolve clause
	if p.peekTokenIs(token.RESOLVE) {
		p.nextToken() // RESOLVE
		if !p.expectPeek(token.COLON) {
			return nil
		}

		// Parse resolve body
		if p.peekTokenIs(token.NEWLINE) {
			p.nextToken()
			if p.peekTokenIs(token.INDENT) {
				p.nextToken() // Move to INDENT token
				p.nextToken() // Move past INDENT to first statement token
				stmt.ResolveBlock = p.parseBlockStatement()
			} else {
				stmt.ResolveBlock = &ast.BlockStatement{
					Token:      p.currToken,
					Statements: []ast.Statement{p.parseStatement()},
				}
			}
		} else {
			p.nextToken()
			stmt.ResolveBlock = &ast.BlockStatement{
				Token:      p.currToken,
				Statements: []ast.Statement{p.parseStatement()},
			}
		}
	}

	// Clean up control stack
	if len(p.controlStack) > 0 {
		p.controlStack = p.controlStack[:len(p.controlStack)-1]
	}

	return stmt
}

func (p *Parser) parseEnsnareStatement() ast.Statement {
	p.errors = append(p.errors, "Unexpected 'ensnare' outside of 'attempt' block")
	return nil
}

func (p *Parser) parseResolveStatement() ast.Statement {
	p.errors = append(p.errors, "Unexpected 'resolve' outside of 'attempt' block")
	return nil
}

func (p *Parser) parseNoneLiteral() ast.Expression {
	return &ast.NoneLiteral{Token: p.currToken}
}

func (p *Parser) parseMatchStatement() ast.Statement {
	currentIndent := p.getCurrentIndent()
	p.controlStack = append(p.controlStack, struct {
		Type        string
		IndentLevel int
		HasElse     bool
		Token       token.Token
	}{
		Type:        "match",
		IndentLevel: currentIndent,
		HasElse:     false,
		Token:       p.currToken,
	})
	stmt := &ast.MatchStatement{Token: p.currToken}

	p.nextToken()
	stmt.MatchValue = p.parseExpression(LOWEST)

	if !p.expectPeek(token.COLON) {
		return nil
	}

	p.skipNewlines()
	if p.peekTokenIs(token.INDENT) {
		p.nextToken()
	}

	stmt.Cases = []*ast.CaseClause{}

	// Arms: "case <expr>:", "case _:" and a bare "_:" default.
	for p.peekTokenIs(token.CASE) || p.peekTokenIs(token.UNDERSCORE) {
		p.nextToken()
		caseClause := &ast.CaseClause{Token: p.currToken}
		if p.currTokenIs(token.CASE) {
			p.nextToken()
		}
		isDefault := p.currTokenIs(token.UNDERSCORE)
		if isDefault {
			caseClause.Condition = &ast.WildcardExpression{Token: p.currToken}
		} else {
			caseClause.Condition = p.parseExpression(LOWEST)
		}
		if !p.expectPeek(token.COLON) {
			return nil
		}
		caseClause.Body = p.parseBody()
		if isDefault {
			stmt.Default = caseClause
		} else {
			stmt.Cases = append(stmt.Cases, caseClause)
		}
	}

	// The DEDENT closing the last arm's block belongs to this statement;
	// consume it so it is not read as closing the enclosing block.
	if p.currTokenIs(token.DEDENT) {
		p.nextToken()
	}

	if len(p.controlStack) > 0 {
		p.controlStack = p.controlStack[:len(p.controlStack)-1]
	}
	return stmt
}

func (p *Parser) skipNewlines() {
	for p.peekTokenIs(token.NEWLINE) {
		p.nextToken()
	}
}

func (p *Parser) parseOtherwise() ast.Expression {
	p.errors = append(p.errors, "'otherwise' can only be used as part of an if statement")
	return nil
}

func (p *Parser) parseSelf() ast.Expression {
	return &ast.Identifier{
		Token: p.currToken,
		Value: "self",
	}
}

func (p *Parser) parseDotExpression(left ast.Expression) ast.Expression {
	exp := &ast.DotExpression{
		Token: p.currToken,
		Left:  left,
	}

	// Accept IDENT or certain keywords that can be used as method names
	if !p.expectPeekMethodName() {
		return nil
	}

	exp.Right = &ast.Identifier{Token: p.currToken, Value: p.currToken.Literal}
	return exp
}

// expectPeekMethodName accepts IDENT or keywords that can be used as method names
func (p *Parser) expectPeekMethodName() bool {
	if p.peekTokenIs(token.IDENT) ||
		p.peekTokenIs(token.INIT) ||
		p.peekTokenIs(token.SPELL) ||
		p.peekTokenIs(token.SELF) {
		p.nextToken()
		return true
	}

	p.peekError(token.IDENT)
	return false
}

func (p *Parser) parseParenExpression() ast.Expression {
	if p.peekTokenIs(token.RPAREN) {
		p.nextToken()
		return &ast.TupleLiteral{
			Token:    p.currToken,
			Elements: []ast.Expression{},
		}
	}

	p.nextToken()
	firstExpr := p.parseExpression(LOWEST)
	if firstExpr == nil {
		return nil
	}

	if p.peekTokenIs(token.COMMA) {
		elements := []ast.Expression{firstExpr}

		for p.peekTokenIs(token.COMMA) {
			p.nextToken()
			if p.peekTokenIs(token.RPAREN) { // (1,) and trailing commas
				break
			}
			p.nextToken()
			nextExpr := p.parseExpression(LOWEST)
			if nextExpr != nil {
				elements = append(elements, nextExpr)
			}
		}

		if !p.expectPeek(token.RPAREN) {
			return nil
		}

		return &ast.TupleLiteral{
			Token:    p.currToken,
			Elements: elements,
		}
	}

	if !p.expectPeek(token.RPAREN) {
		return nil
	}

	return firstExpr
}

func (p *Parser) parseHashLiteral() ast.Expression {
	hash := &ast.HashLiteral{Token: p.currToken}
	hash.Pairs = make(map[ast.Expression]ast.Expression)

	// Skip newlines and indentation after opening brace
	p.skipNewlines()
	if p.peekTokenIs(token.INDENT) {
		p.nextToken()
	}

	for !p.peekTokenIs(token.RBRACE) {
		// Skip any newlines before key
		p.skipNewlines()

		// Check for DEDENT which might precede closing brace
		if p.peekTokenIs(token.DEDENT) {
			p.nextToken()
			p.skipNewlines()
			// After dedent, we should find the closing brace
			if p.peekTokenIs(token.RBRACE) {
				break
			}
		}

		// Check again for closing brace after handling dedent/newlines
		if p.peekTokenIs(token.RBRACE) {
			break
		}

		p.nextToken()

		// Parse the key without comma being an infix operator
		commaFn := p.infixParseFns[token.COMMA]
		delete(p.infixParseFns, token.COMMA)
		key := p.parseExpression(LOWEST)
		if commaFn != nil {
			p.infixParseFns[token.COMMA] = commaFn
		}

		if !p.expectPeek(token.COLON) {
			return nil
		}
		p.nextToken()

		// Parse the value without comma being an infix operator
		commaFn = p.infixParseFns[token.COMMA]
		delete(p.infixParseFns, token.COMMA)
		value := p.parseExpression(LOWEST)
		if commaFn != nil {
			p.infixParseFns[token.COMMA] = commaFn
		}

		hash.Pairs[key] = value
		hash.Keys = append(hash.Keys, key)

		// Check what comes after the value
		if p.peekTokenIs(token.COMMA) {
			p.nextToken()    // consume comma
			p.skipNewlines() // skip any newlines after comma
		} else if p.peekTokenIs(token.NEWLINE) || p.peekTokenIs(token.DEDENT) || p.peekTokenIs(token.RBRACE) {
			// These are all valid separators/terminators
			// Don't consume them here, let the loop handle them
		} else {
			// If it's not a valid separator/terminator, it's an error
			p.errors = append(p.errors, "expected comma, newline, or closing brace after value in hash literal")
			return nil
		}
	}

	if !p.expectPeek(token.RBRACE) {
		return nil
	}
	return hash
}

func (p *Parser) parseTupleLiteral() ast.Expression {
	tuple := &ast.TupleLiteral{Token: p.currToken}
	tuple.Elements = p.parseExpressionList(token.RPAREN)
	return tuple
}

func (p *Parser) parseFloatLiteral() ast.Expression {
	lit := &ast.FloatLiteral{Token: p.currToken}
	value, err := strconv.ParseFloat(strings.ReplaceAll(p.currToken.Literal, "_", ""), 64)
	if err != nil {
		msg := fmt.Sprintf("could not parse %q as float", p.currToken.Literal)
		p.errors = append(p.errors, msg)
		return nil
	}
	lit.Value = value
	return lit
}

// parseIndexExpression parses x[i] and the slices x[a:b] and x[a:b:c], where
// every slice part is optional.
func (p *Parser) parseIndexExpression(left ast.Expression) ast.Expression {
	tok := p.currToken
	var parts [3]ast.Expression
	colons := 0
	p.nextToken()
	for !p.currTokenIs(token.RBRACK) {
		switch {
		case p.currTokenIs(token.EOF):
			p.errors = append(p.errors, fmt.Sprintf("line %d: unclosed '['", tok.Line))
			return nil
		case p.currTokenIs(token.COLON):
			if colons++; colons > 2 {
				p.errors = append(p.errors, fmt.Sprintf("line %d: a slice takes at most start:stop:step", tok.Line))
				return nil
			}
			p.nextToken()
		case parts[colons] != nil:
			p.peekError(token.RBRACK)
			return nil
		default:
			parts[colons] = p.parseExpression(LOWEST)
			if !p.peekTokenIs(token.COLON) && !p.peekTokenIs(token.RBRACK) {
				p.peekError(token.RBRACK)
				return nil
			}
			p.nextToken()
		}
	}
	if colons == 0 {
		if parts[0] == nil {
			p.errors = append(p.errors, fmt.Sprintf("line %d: empty index []", tok.Line))
			return nil
		}
		return &ast.IndexExpression{Token: tok, Left: left, Index: parts[0]}
	}
	return &ast.SliceExpression{Token: tok, Left: left, Start: parts[0], End: parts[1], Step: parts[2]}
}

func (p *Parser) parseExpressionList(end token.TokenType) []ast.Expression {
	list := []ast.Expression{}
	if p.peekTokenIs(end) {
		p.nextToken()
		return list
	}
	p.nextToken()
	list = append(list, p.parseExpression(LOWEST))
	for p.peekTokenIs(token.COMMA) {
		p.nextToken()
		if p.peekTokenIs(end) { // trailing comma
			break
		}
		p.nextToken()
		list = append(list, p.parseExpression(LOWEST))
	}
	if !p.expectPeek(end) {
		return nil
	}
	return list
}

func (p *Parser) parseArrayLiteral() ast.Expression {
	array := &ast.ArrayLiteral{Token: p.currToken}
	array.Elements = p.parseExpressionList(token.RBRACK)
	return array
}

func (p *Parser) registerPrefix(tokenType token.TokenType, fn prefixParseFn) {
	p.prefixParseFns[tokenType] = fn
}

func (p *Parser) registerInfix(tokenType token.TokenType, fn infixParseFn) {
	p.infixParseFns[tokenType] = fn
}

func (p *Parser) registerPostfix(tokenType token.TokenType, fn postfixParseFn) {
	p.postfixParseFns[tokenType] = fn
}

func (p *Parser) registerStatement(tokenType token.TokenType, fn func() ast.Statement) {
	p.statementParseFns[tokenType] = fn
}

func (p *Parser) Errors() []string {
	return p.errors
}

func (p *Parser) parseStringLiteral() ast.Expression {
	return &ast.StringLiteral{Token: p.currToken, Value: p.currToken.Literal}
}

func (p *Parser) parseBoolean() ast.Expression {
	value := (p.currToken.Type == token.TRUE)
	return &ast.Boolean{Token: p.currToken, Value: value}
}

func (p *Parser) peekError(t token.TokenType) {
	msg := fmt.Sprintf("at line %d, column %d: expected next token to be %s, got %s instead",
		p.peekToken.Line, p.peekToken.Column, t, p.peekToken.Type)
	p.errors = append(p.errors, msg)
}

func (p *Parser) addError(message string) {
	msg := fmt.Sprintf("at line %d, column %d: %s",
		p.currToken.Line, p.currToken.Column, message)
	p.errors = append(p.errors, msg)
}

func (p *Parser) addErrorWithToken(message string, tok token.Token) {
	msg := fmt.Sprintf("at line %d, column %d: %s",
		tok.Line, tok.Column, message)
	p.errors = append(p.errors, msg)
}

func (p *Parser) nextToken() {
	p.currToken = p.peekToken
	p.updateIndentStack(p.currToken)
	p.peekToken = p.l.NextToken()
}

func (p *Parser) ParseProgram() *ast.Program {
	program := &ast.Program{}
	program.Statements = []ast.Statement{}

	for p.currToken.Type != token.EOF {
		// Handle indentation errors immediately
		if p.currToken.Type == token.INDENT_ERROR {
			p.addErrorWithToken(p.currToken.Literal, p.currToken)
			p.nextToken()
			continue
		}

		// Skip blank lines, indentation dedents, and semicolons
		for p.currToken.Type == token.NEWLINE ||
			p.currToken.Type == token.INDENT ||
			p.currToken.Type == token.DEDENT ||
			p.currToken.Type == token.SEMICOLON {
			p.nextToken()
			if p.currToken.Type == token.EOF {
				break
			}
		}

		stmt := p.parseStatement()
		if stmt != nil {
			program.Statements = append(program.Statements, stmt)
		}
		p.nextToken()
	}
	return program
}

func (p *Parser) parseStatement() ast.Statement {
	if p.currToken.Type == token.NEWLINE || p.currToken.Type == token.EOF ||
		p.currToken.Type == token.INDENT || p.currToken.Type == token.DEDENT {
		return nil
	}
	// Handle indentation errors from the lexer
	if p.currToken.Type == token.INDENT_ERROR {
		p.addErrorWithToken(p.currToken.Literal, p.currToken)
		return nil
	}
	if p.rejectPythonKeyword() {
		return nil
	}
	switch p.currToken.Type {
	case token.IF:
		return p.parseIfStatement()
	case token.ELSE:
		if !validateElseStatement(p) {
			p.errors = append(p.errors, "Unexpected 'else' without matching 'if'")
			return nil
		}
		return p.parseElseStatement()
	case token.WHILE:
		return p.parseWhileStatement()
	case token.GRIMOIRE:
		return p.parseGrimoireDefinition()
	case token.SPELL, token.INIT:
		return p.parseFunctionDefinition()
	case token.FOR:
		return p.parseForStatement()
	case token.RETURN:
		return p.parseReturnStatement()
	case token.IMPORT:
		return p.parseImportStatement()
	case token.MATCH:
		return p.parseMatchStatement()
	case token.ATTEMPT:
		return p.parseAttemptStatement()
	case token.MAIN:
		return p.parseMainStatement()
	case token.RESOLVE:
		return p.parseResolveStatement()
	case token.RAISE:
		return p.parseRaiseStatement()
	case token.ARCANE:
		return p.parseArcaneGrimoire()
	case token.IGNORE:
		return p.parseIgnoreStatement()
	case token.SKIP:
		return p.parseSkipStatement()
	case token.STOP:
		return p.parseStopStatement()
	case token.DIVERGE:
		return p.parseDivergeStatement()
	case token.CONVERGE:
		return p.parseConvergeStatement()
	case token.CHECK:
		return p.parseCheckStatement()
	case token.GLOBAL:
		return p.parseGlobalStatement()
	case token.NONLOCAL:
		return &ast.NonlocalStatement{Token: p.currToken, Names: p.parseNameList()}
	case token.AUTOCLOSE:
		return p.parseWithStatement()
	}
	leftExpr := p.parseAssignmentLHS()
	if leftExpr == nil {
		return nil
	}
	if p.peekTokenIs(token.COLON) || p.peekTokenIs(token.ASSIGN) ||
		p.peekTokenIs(token.INCREMENT) ||
		p.peekTokenIs(token.DECREMENT) ||
		p.peekTokenIs(token.MULTASSGN) ||
		p.peekTokenIs(token.DIVASSGN) {
		return p.finishAssignmentStatement(leftExpr)
	}

	// Check for unpack operator
	if p.peekTokenIs(token.UNPACK) {
		p.nextToken() // move to <- token
		return p.parseUnpackStatement(leftExpr)
	}

	stmt := &ast.ExpressionStatement{
		Token:      p.currToken,
		Expression: leftExpr,
	}

	if p.peekTokenIs(token.NEWLINE) || p.peekTokenIs(token.SEMICOLON) {
		p.nextToken()
	}
	return stmt
}

func (p *Parser) parseElseStatement() ast.Statement {
	elseStmt := &ast.ElseStatement{Token: p.currToken}

	if !p.expectPeek(token.COLON) {
		return nil
	}

	if p.peekTokenIs(token.NEWLINE) {
		p.nextToken()
		if p.peekTokenIs(token.INDENT) {
			p.nextToken()
			elseStmt.Body = p.parseBlockStatement()
		} else {
			elseStmt.Body = &ast.BlockStatement{
				Token:      p.currToken,
				Statements: []ast.Statement{p.parseStatement()},
			}
		}
	} else {
		p.nextToken()
		elseStmt.Body = &ast.BlockStatement{
			Token:      p.currToken,
			Statements: []ast.Statement{p.parseStatement()},
		}
	}

	return elseStmt
}

func validateElseStatement(p *Parser) bool {
	currentIndent := p.getCurrentIndent()

	validElse := false
	elseIndex := -1

	for i := len(p.controlStack) - 1; i >= 0; i-- {
		ctrl := p.controlStack[i]
		if ctrl.Type == "if" && ctrl.IndentLevel == currentIndent && !ctrl.HasElse {
			validElse = true
			elseIndex = i
			break
		}

		if ctrl.IndentLevel < currentIndent {
			break
		}
	}

	if validElse && elseIndex >= 0 {
		ctrl := p.controlStack[elseIndex]
		ctrl.HasElse = true
		p.controlStack[elseIndex] = ctrl
	}

	return validElse
}

func (p *Parser) finishAssignmentStatement(leftExpr ast.Expression) ast.Statement {
	var typeHint ast.Expression = nil

	if _, ok := leftExpr.(*ast.Identifier); ok {
		if p.peekTokenIs(token.COLON) {
			p.nextToken()
			if !p.expectPeek(token.IDENT) {
				return nil
			}
			typeHint = &ast.Identifier{Token: p.currToken, Value: p.currToken.Literal}
		}
	}

	if !p.peekTokenIs(token.ASSIGN) {
		return nil
	}
	p.nextToken()

	stmt := &ast.AssignStatement{
		Token:    p.currToken,
		Name:     leftExpr,
		Operator: p.currToken.Literal,
		TypeHint: typeHint,
	}

	p.nextToken()
	stmt.Value = p.parseAssignmentRHS()
	return stmt
}

func (p *Parser) expectPeek(t token.TokenType) bool {
	if p.peekTokenIs(t) {
		p.nextToken()
		return true
	}

	// Modified parameter context handling
	if p.parsingParameters {
		// Handle type hints without IN expectation
		if t == token.COLON && p.peekTokenIs(token.COLON) {
			p.inTypeHintContext = true
			return true
		}

		// Allow commas in parameter lists
		if t == token.COMMA && p.peekTokenIs(token.COMMA) {
			return true
		}
	}

	p.peekError(t)
	return false
}

func (p *Parser) parseAssignmentStatement() *ast.AssignStatement {
	stmt := &ast.AssignStatement{Token: p.currToken}

	if p.currToken.Type == token.IDENT || p.currToken.Type == token.SELF {
		stmt.Name = p.parseExpression(LOWEST)
	} else {
		p.errors = append(p.errors, "Invalid assignment target")
		return nil
	}

	if !p.expectPeek(token.ASSIGN) {
		return nil
	}
	stmt.Operator = p.currToken.Literal

	p.nextToken()
	stmt.Value = p.parseExpression(LOWEST)

	return stmt
}

func (p *Parser) parseReturnStatement() ast.Statement {
	stmt := &ast.ReturnStatement{Token: p.currToken}
	p.nextToken()
	stmt.ReturnValue = p.parseExpression(LOWEST)

	if p.peekTokenIs(token.NEWLINE) {
		p.nextToken()
	}
	return stmt
}

func (p *Parser) parseExpressionStatement() *ast.ExpressionStatement {
	stmt := &ast.ExpressionStatement{Token: p.currToken}

	stmt.Expression = p.parseExpression(LOWEST)

	if p.peekTokenIs(token.NEWLINE) {
		p.nextToken()
	}

	return stmt
}

func (p *Parser) currTokenIs(t token.TokenType) bool {
	return p.currToken.Type == t
}

func (p *Parser) peekTokenIs(t token.TokenType) bool {
	return p.peekToken.Type == t
}

func (p *Parser) parseExpression(precedence int) ast.Expression {
	prefix := p.prefixParseFns[p.currToken.Type]
	if prefix == nil {
		p.noPrefixParseFnError(p.currToken.Type)
		return nil
	}

	leftExp := prefix()
	for !p.peekTokenIs(token.NEWLINE) &&
		!p.peekTokenIs(token.SEMICOLON) &&
		!p.peekTokenIs(token.EOF) &&
		!p.peekTokenIs(token.COMMA) &&
		precedence < p.peekPrecedence() {

		if postfixFn, ok := p.postfixParseFns[p.peekToken.Type]; ok {
			p.nextToken()
			leftExp = postfixFn(leftExp)
			continue
		}

		infixFn := p.infixParseFns[p.peekToken.Type]
		if infixFn == nil {
			return leftExp
		}
		p.nextToken()
		leftExp = infixFn(leftExp)
	}
	return leftExp
}

func (p *Parser) peekPrecedence() int {
	if p, ok := precedences[p.peekToken.Type]; ok {
		return p
	}
	return LOWEST
}

func (p *Parser) currPrecedence() int {
	if p, ok := precedences[p.currToken.Type]; ok {
		return p
	}
	return LOWEST
}

func (p *Parser) noPrefixParseFnError(t token.TokenType) {
	msg := fmt.Sprintf("no prefix parse function for %s found", t)
	p.errors = append(p.errors, msg)
}

// pythonKeywords maps Python keywords Carrion spells differently to the
// Carrion form, for errors that teach instead of puzzle.
var pythonKeywords = map[string]string{
	"def": "spell name(args):", "class": "grim Name:", "try": "attempt:", "except": "ensnare (ErrorType) as e:",
	"finally": "resolve:", "elif": "otherwise condition:", "pass": "ignore", "break": "stop", "continue": "skip",
	"lambda": "spell (args): expression", "assert": "check(condition, message)", "with": "autoclose expression as name:",
}

// rejectPythonKeyword reports (and records an error) when the current token
// is a Python keyword used as one. A name followed by =, ., (, [ or , is an
// ordinary variable use and is left alone, so `pass = 1` still works.
func (p *Parser) rejectPythonKeyword() bool {
	carrion, ok := pythonKeywords[p.currToken.Literal]
	if !ok || p.currToken.Type != token.IDENT {
		return false
	}
	switch p.peekToken.Type {
	case token.ASSIGN, token.INCREMENT, token.DECREMENT, token.MULTASSGN, token.DIVASSGN, token.INTDIVASSGN,
		token.MODASSGN, token.POWASSGN, token.PLUS_INCREMENT, token.MINUS_DECREMENT,
		token.COMMA, token.RPAREN, token.RBRACK, token.RBRACE:
		return false
	}
	if p.infixParseFns[p.peekToken.Type] != nil { // pass.x, pass(1), pass + 1
		return false
	}
	p.addErrorWithToken(fmt.Sprintf("'%s' is Python; Carrion writes: %s", p.currToken.Literal, carrion), p.currToken)
	for !p.peekTokenIs(token.NEWLINE) && !p.peekTokenIs(token.EOF) { // the rest of the line would only add noise
		p.nextToken()
	}
	return true
}

func (p *Parser) parseIdentifier() ast.Expression {
	if p.currToken.Literal == "lambda" {
		tok := p.currToken
		if p.rejectPythonKeyword() { // error recorded; a placeholder avoids a second, misleading one
			return &ast.Identifier{Token: tok, Value: tok.Literal}
		}
	}
	return &ast.Identifier{
		Token: p.currToken,
		Value: p.currToken.Literal,
	}
}

func (p *Parser) parseIntegerLiteral() ast.Expression {
	lit := &ast.IntegerLiteral{Token: p.currToken}

	value, err := strconv.ParseInt(p.currToken.Literal, 0, 64)
	if err != nil {
		msg := fmt.Sprintf("could not parse %q as integer", p.currToken.Literal)
		p.errors = append(p.errors, msg)
		return nil
	}

	lit.Value = value
	return lit
}

func (p *Parser) parsePrefixExpression() ast.Expression {
	expression := &ast.PrefixExpression{
		Token:    p.currToken,
		Operator: p.currToken.Literal,
	}

	// "not" binds looser than comparisons: not a == b means not (a == b).
	precedence := PREFIX
	if expression.Operator == "not" {
		precedence = LOGICAL_NOT
	}
	p.nextToken()
	expression.Right = p.parseExpression(precedence)

	return expression
}

func (p *Parser) parseInfixExpression(left ast.Expression) ast.Expression {
	expression := &ast.InfixExpression{
		Token:    p.currToken,
		Operator: p.currToken.Literal,
		Left:     left,
	}

	precedence := p.currPrecedence()
	if expression.Operator == "**" {
		precedence-- // right-associative: 2 ** 3 ** 2 == 2 ** 9
	}
	p.nextToken()
	expression.Right = p.parseExpression(precedence)
	if expression.Right == nil {
		msg := fmt.Sprintf("no right-hand expression for infix operator %q", expression.Operator)
		p.errors = append(p.errors, msg)
		return nil
	}
	return expression
}

func (p *Parser) parsePostfixExpression(left ast.Expression) ast.Expression {
	return &ast.PostfixExpression{
		Token:    p.currToken,
		Operator: p.currToken.Literal,
		Left:     left,
	}
}

func (p *Parser) parseIfStatement() ast.Statement {
	stmt := &ast.IfStatement{Token: p.currToken}

	currentIndent := p.getCurrentIndent()
	p.controlStack = append(p.controlStack, struct {
		Type        string
		IndentLevel int
		HasElse     bool
		Token       token.Token
	}{
		Type:        "if",
		IndentLevel: currentIndent,
		HasElse:     false,
		Token:       p.currToken,
	})

	if p.peekTokenIs(token.LPAREN) {
		p.nextToken()
		p.nextToken()
		stmt.Condition = p.parseExpression(LOWEST)
		if !p.expectPeek(token.RPAREN) {
			return nil
		}
	} else {
		p.nextToken()
		stmt.Condition = p.parseExpression(LOWEST)
	}

	if !p.expectPeek(token.COLON) {
		return nil
	}

	if p.peekTokenIs(token.NEWLINE) {
		p.nextToken()
		if p.peekTokenIs(token.INDENT) {
			p.nextToken() // Move to INDENT token
			p.nextToken() // Move past INDENT to first statement token
			stmt.Consequence = p.parseBlockStatement()
		} else {
			stmt.Consequence = &ast.BlockStatement{
				Token:      p.currToken,
				Statements: []ast.Statement{p.parseStatement()},
			}
		}
	} else {
		p.nextToken()
		stmt.Consequence = &ast.BlockStatement{
			Token:      p.currToken,
			Statements: []ast.Statement{p.parseStatement()},
		}
	}

	for p.peekTokenIs(token.OTHERWISE) {
		p.nextToken()
		branch := ast.OtherwiseBranch{Token: p.currToken}

		if p.peekTokenIs(token.LPAREN) {
			p.nextToken()
			p.nextToken()
			branch.Condition = p.parseExpression(LOWEST)
			if !p.expectPeek(token.RPAREN) {
				return nil
			}
		} else {
			p.nextToken()
			branch.Condition = p.parseExpression(LOWEST)
		}

		if !p.expectPeek(token.COLON) {
			return nil
		}

		if p.peekTokenIs(token.NEWLINE) {
			p.nextToken()
			if p.peekTokenIs(token.INDENT) {
				p.nextToken() // Move to INDENT token
				p.nextToken() // Move past INDENT to first statement token
				branch.Consequence = p.parseBlockStatement()
			} else {
				branch.Consequence = &ast.BlockStatement{
					Token:      p.currToken,
					Statements: []ast.Statement{p.parseStatement()},
				}
			}
		} else {
			p.nextToken()
			branch.Consequence = &ast.BlockStatement{
				Token:      p.currToken,
				Statements: []ast.Statement{p.parseStatement()},
			}
		}

		stmt.OtherwiseBranches = append(stmt.OtherwiseBranches, branch)
	}

	if p.peekTokenIs(token.ELSE) {
		p.nextToken()
		if !p.expectPeek(token.COLON) {
			return nil
		}

		if p.peekTokenIs(token.NEWLINE) {
			p.nextToken()
			if p.peekTokenIs(token.INDENT) {
				p.nextToken() // Move to INDENT token
				p.nextToken() // Move past INDENT to first statement token
				stmt.Alternative = p.parseBlockStatement()
			} else {
				stmt.Alternative = &ast.BlockStatement{
					Token:      p.currToken,
					Statements: []ast.Statement{p.parseStatement()},
				}
			}
		} else {
			p.nextToken()
			stmt.Alternative = &ast.BlockStatement{
				Token:      p.currToken,
				Statements: []ast.Statement{p.parseStatement()},
			}
		}
	}

	if len(p.controlStack) > 0 {
		p.controlStack = p.controlStack[:len(p.controlStack)-1]
	}

	return stmt
}

func (p *Parser) getCurrentIndent() int {
	return len(p.contextStack)
}

func (p *Parser) getIndentLevel() int {
	if len(p.indentStack) == 0 {
		return 0
	}
	return p.indentStack[len(p.indentStack)-1]
}

func (p *Parser) updateIndentStack(tok token.Token) {
	switch tok.Type {
	case token.INDENT:
		indent := max(tok.Column-1, 0)
		p.indentStack = append(p.indentStack, indent)
	case token.DEDENT:
		if len(p.indentStack) > 1 {
			p.indentStack = p.indentStack[:len(p.indentStack)-1]
		}
	}
}

func (p *Parser) parseBlockStatement() *ast.BlockStatement {
	block := &ast.BlockStatement{Token: p.currToken}
	block.Statements = []ast.Statement{}
	prevIndent := p.getCurrentIndent()
	blockIndent := p.getIndentLevel()

	for !p.currTokenIs(token.EOF) {
		if p.currTokenIs(token.DEDENT) {
			if p.getIndentLevel() < blockIndent {
				break
			}
			p.nextToken()
			continue
		}

		stmt := p.parseStatement()
		if stmt != nil {
			block.Statements = append(block.Statements, stmt)
		}
		p.nextToken()
	}

	currentIndent := p.getCurrentIndent()
	if currentIndent < prevIndent {
		for i := len(p.controlStack) - 1; i >= 0; i-- {
			if p.controlStack[i].IndentLevel >= prevIndent {
				p.controlStack = append(p.controlStack[:i], p.controlStack[i+1:]...)
			} else {
				break
			}
		}
	}
	return block
}

func (p *Parser) parseGroupedExpression() ast.Expression {
	p.nextToken()

	exp := p.parseExpression(LOWEST)

	if !p.expectPeek(token.RPAREN) {
		return nil
	}

	return exp
}

func (p *Parser) parseCallExpression(function ast.Expression) ast.Expression {
	exp := &ast.CallExpression{Token: p.currToken, Function: function}
	exp.Arguments = p.parseCallArguments()
	return exp
}

func (p *Parser) parseCallArguments() []ast.Expression {
	args := []ast.Expression{}

	if p.peekTokenIs(token.RPAREN) {
		p.nextToken()
		return args
	}

	p.nextToken()
	args = append(args, p.parseCallArgument())

	for p.peekTokenIs(token.COMMA) {
		p.nextToken()
		if p.peekTokenIs(token.RPAREN) { // trailing comma
			break
		}
		p.nextToken()
		args = append(args, p.parseCallArgument())
	}

	if !p.expectPeek(token.RPAREN) {
		return nil
	}

	return args
}

// parseCallArgument parses a single call argument, which can be either:
// - A named argument: `name=value`
// - A positional argument: any expression
func (p *Parser) parseCallArgument() ast.Expression {
	// Check: IDENT followed by ASSIGN = named argument
	if p.currTokenIs(token.IDENT) && p.peekTokenIs(token.ASSIGN) {
		nameToken := p.currToken
		name := &ast.Identifier{Token: nameToken, Value: nameToken.Literal}
		p.nextToken() // consume IDENT, now on ASSIGN
		p.nextToken() // consume ASSIGN, now on value
		value := p.parseExpression(LOWEST)
		return &ast.NamedArgument{Token: nameToken, Name: name, Value: value}
	}
	return p.parseExpression(LOWEST)
}

func (p *Parser) parseForStatement() ast.Statement {
	currentIndent := p.getCurrentIndent()
	p.controlStack = append(p.controlStack, struct {
		Type        string
		IndentLevel int
		HasElse     bool
		Token       token.Token
	}{
		Type:        "for",
		IndentLevel: currentIndent,
		HasElse:     false,
		Token:       p.currToken,
	})

	// Create a new ForStatement.
	fs := &ast.ForStatement{Token: p.currToken}

	// --- Parse the loop variable(s) - support both single variables and tuple unpacking ---
	// Accept either IDENT or DOTDOT (..) as discard variable
	if !p.peekTokenIs(token.IDENT) && !p.peekTokenIs(token.DOTDOT) {
		p.peekError(token.IDENT)
		return nil
	}
	p.nextToken()

	// Start with the first identifier (or discard)
	firstVar := &ast.Identifier{Token: p.currToken, Value: p.currToken.Literal}

	// Check if there are more variables (tuple unpacking)
	if p.peekTokenIs(token.COMMA) {
		// Multiple variables - create a tuple literal
		variables := []ast.Expression{firstVar}

		// Parse remaining variables
		for p.peekTokenIs(token.COMMA) {
			p.nextToken() // consume comma
			// Accept either IDENT or DOTDOT (..) as discard variable
			if !p.peekTokenIs(token.IDENT) && !p.peekTokenIs(token.DOTDOT) {
				p.peekError(token.IDENT)
				return nil
			}
			p.nextToken()
			nextVar := &ast.Identifier{Token: p.currToken, Value: p.currToken.Literal}
			variables = append(variables, nextVar)
		}

		// Create tuple literal for multiple variables
		tupleLiteral := &ast.TupleLiteral{
			Token:    firstVar.Token,
			Elements: variables,
		}
		fs.Variable = tupleLiteral
	} else {
		// Single variable
		fs.Variable = firstVar
	}

	// --- Expect the 'in' keyword ---
	if !p.expectPeek(token.IN) {
		return nil
	}

	// Advance to the first token of the iterable expression.
	p.nextToken()
	fs.Iterable = p.parseExpression(LOWEST)

	// --- Expect a colon ---
	if !p.expectPeek(token.COLON) {
		return nil
	}

	fs.Body = p.parseBody()
	fs.Alternative = p.parseLoopElse()

	if len(p.controlStack) > 0 {
		p.controlStack = p.controlStack[:len(p.controlStack)-1]
	}

	// Return fs as an ast.Statement (note: *ast.ForStatement implements ast.Statement).
	return fs
}

func (p *Parser) parseFunctionDefinition() ast.Statement {
	currentIndent := p.getCurrentIndent()
	p.controlStack = append(p.controlStack, struct {
		Type        string
		IndentLevel int
		HasElse     bool
		Token       token.Token
	}{
		Type:        "spell",
		IndentLevel: currentIndent,
		HasElse:     false,
		Token:       p.currToken,
	})
	stmt := &ast.FunctionDefinition{Token: p.currToken}

	if p.currTokenIs(token.SPELL) {
		p.nextToken()
	}

	if p.currToken.Type == token.INIT {
		stmt.Name = &ast.Identifier{
			Token: p.currToken,
			Value: "init",
		}
	} else if p.currToken.Type == token.IDENT {
		stmt.Name = &ast.Identifier{
			Token: p.currToken,
			Value: p.currToken.Literal,
		}
	} else {
		p.errors = append(p.errors, "Expected function name or 'init' after 'spell'")
		return nil
	}

	if !p.expectPeek(token.LPAREN) {
		p.errors = append(p.errors, "Expected '(' after function name")
		return nil
	}

	stmt.Parameters = p.parseFunctionParameters()

	// CRITICAL FIX: Explicitly exit parameter parsing mode
	p.parsingParameters = false

	// Check for return type hint with -> syntax
	if p.peekTokenIs(token.ARROW) {
		p.nextToken() // Move to -> token
		p.nextToken() // Move past -> to type expression
		stmt.ReturnType = p.parseExpression(LOWEST)
	}

	if !p.expectPeek(token.COLON) {
		p.errors = append(p.errors, "Expected ':' after parameter list or return type")
		return nil
	}

	// Same-line body (spell f(): return 1) or an indented block; anything
	// else is "expected an indented block", never the next top-level line.
	stmt.Body = p.parseBody()

	if len(stmt.Body.Statements) > 0 {
		if exprStmt, ok := stmt.Body.Statements[0].(*ast.ExpressionStatement); ok {
			if strLit, ok := exprStmt.Expression.(*ast.StringLiteral); ok {
				if strLit.Token.Type == token.DOCSTRING {
					stmt.DocString = strLit
					stmt.Body.Statements = stmt.Body.Statements[1:]
				}
			}
		}
	}

	if len(p.controlStack) > 0 {
		p.controlStack = p.controlStack[:len(p.controlStack)-1]
	}
	return stmt
}

// parseFunctionLiteral parses an anonymous spell in expression position:
// spell (params): body. Inside brackets the body is one statement, like a
// lambda; as the right side of an assignment it may be an indented block.
func (p *Parser) parseFunctionLiteral() ast.Expression {
	lit := &ast.FunctionLiteral{Token: p.currToken}
	if !p.expectPeek(token.LPAREN) {
		return nil
	}
	lit.Parameters = p.parseFunctionParameters()
	p.parsingParameters = false
	if !p.expectPeek(token.COLON) {
		return nil
	}
	lit.Body = p.parseBody()
	return lit
}

func (p *Parser) parseFunctionParameters() []ast.Expression {
	p.parsingParameters = true
	defer func() {
		p.parsingParameters = false
		p.inTypeHintContext = false
	}()

	parameters := []ast.Expression{}
	if p.peekTokenIs(token.RPAREN) {
		p.nextToken()
		return parameters
	}
	p.nextToken()
	for {
		param := p.parseParameter()
		if param == nil {
			return []ast.Expression{}
		}
		parameters = append(parameters, param)
		if !p.peekTokenIs(token.COMMA) {
			break
		}
		p.nextToken()
		if p.peekTokenIs(token.RPAREN) { // trailing comma
			break
		}
		p.nextToken()
	}
	if !p.expectPeek(token.RPAREN) {
		return []ast.Expression{}
	}
	return parameters
}

// parseParameter parses one of: name, *name, name: Type, name = default.
// Plain names stay bare identifiers; anything richer becomes an ast.Parameter.
func (p *Parser) parseParameter() ast.Expression {
	param := &ast.Parameter{}
	if p.currTokenIs(token.ASTERISK) {
		param.Variadic = true
		p.nextToken()
	}
	if !p.currTokenIs(token.IDENT) && !p.currTokenIs(token.SELF) {
		p.addErrorWithToken(fmt.Sprintf("expected parameter name, got %s", p.currToken.Type), p.currToken)
		return nil
	}
	param.Name = &ast.Identifier{Token: p.currToken, Value: p.currToken.Literal}

	if p.peekTokenIs(token.COLON) {
		p.nextToken()
		if !p.expectPeek(token.IDENT) {
			return nil
		}
		param.TypeHint = &ast.Identifier{Token: p.currToken, Value: p.currToken.Literal}
	}
	if p.peekTokenIs(token.ASSIGN) {
		if param.Variadic {
			p.addErrorWithToken("variadic parameter cannot have a default value", p.peekToken)
			return nil
		}
		p.nextToken()
		p.nextToken()
		param.DefaultValue = p.parseExpression(LOWEST)
	}
	if !param.Variadic && param.TypeHint == nil && param.DefaultValue == nil {
		return param.Name
	}
	return param
}

func (p *Parser) parseWhileStatement() ast.Statement {
	currentIndent := p.getCurrentIndent()
	p.controlStack = append(p.controlStack, struct {
		Type        string
		IndentLevel int
		HasElse     bool
		Token       token.Token
	}{
		Type:        "while",
		IndentLevel: currentIndent,
		HasElse:     false,
		Token:       p.currToken,
	})
	stmt := &ast.WhileStatement{Token: p.currToken}

	if p.peekTokenIs(token.LPAREN) {
		p.nextToken()
		p.nextToken()
		stmt.Condition = p.parseExpression(LOWEST)

		if !p.expectPeek(token.RPAREN) {
			return nil
		}
	} else {
		p.nextToken()
		stmt.Condition = p.parseExpression(LOWEST)
	}

	if !p.expectPeek(token.COLON) {
		return nil
	}

	for p.peekTokenIs(token.NEWLINE) {
		p.nextToken()
	}

	if p.peekTokenIs(token.INDENT) {
		p.nextToken() // Move to INDENT token
		p.nextToken() // Move past INDENT to first statement token
		stmt.Body = p.parseBlockStatement()
	} else {
		stmt.Body = p.parseBlockStatement()
	}
	stmt.Alternative = p.parseLoopElse()
	if len(p.controlStack) > 0 {
		p.controlStack = p.controlStack[:len(p.controlStack)-1]
	}
	return stmt
}

func (p *Parser) parseGrimoireDefinition() ast.Statement {
	currentIndent := p.getCurrentIndent()
	p.controlStack = append(p.controlStack, struct {
		Type        string
		IndentLevel int
		HasElse     bool
		Token       token.Token
	}{
		Type:        "grim",
		IndentLevel: currentIndent,
		HasElse:     false,
		Token:       p.currToken,
	})
	stmt := &ast.GrimoireDefinition{Token: p.currToken}

	if !p.expectPeek(token.IDENT) {
		return nil
	}
	stmt.Name = &ast.Identifier{Token: p.currToken, Value: p.currToken.Literal}

	if p.peekTokenIs(token.LPAREN) {
		p.nextToken()
		p.nextToken()
		stmt.Inherits = &ast.Identifier{Token: p.currToken, Value: p.currToken.Literal}
		if !p.expectPeek(token.RPAREN) {
			return nil
		}
	}

	if !p.expectPeek(token.COLON) {
		return nil
	}

	stmt.Methods = []*ast.FunctionDefinition{}

	if p.peekTokenIs(token.NEWLINE) {
		p.nextToken()
		if p.peekTokenIs(token.INDENT) {
			p.nextToken() // Move to INDENT token

			p.contextStack = append(p.contextStack, "grim")
			defer func() {
				p.contextStack = p.contextStack[:len(p.contextStack)-1]
			}()

			block := p.parseBlockStatement()

			if len(block.Statements) > 0 {
				if exprStmt, ok := block.Statements[0].(*ast.ExpressionStatement); ok {
					if strLit, ok := exprStmt.Expression.(*ast.StringLiteral); ok {
						if strLit.Token.Type == token.DOCSTRING {
							stmt.DocString = strLit
							block.Statements = block.Statements[1:]
						}
					}
				}
			}

			for _, s := range block.Statements {
				if exprStmt, ok := s.(*ast.ExpressionStatement); ok {
					if strLit, ok := exprStmt.Expression.(*ast.StringLiteral); ok {
						if strLit.Token.Type == token.DOCSTRING {
							continue
						}
					}
				}

				if fnDef, ok := s.(*ast.FunctionDefinition); ok {
					if fnDef.Name.Value == "init" {
						stmt.InitMethod = fnDef
					} else {
						stmt.Methods = append(stmt.Methods, fnDef)
					}
				} else {
					continue
				}
			}
		}
	} else {
		for p.peekTokenIs(token.SPELL) || p.peekTokenIs(token.INIT) {
			p.nextToken()
			fnStmt := p.parseFunctionDefinition()
			if fnStmt == nil {
				p.errors = append(p.errors, "Invalid function definition in single-line grim")
				return stmt
			}
			fnDef := fnStmt.(*ast.FunctionDefinition)
			if fnDef.Name.Value == "init" {
				stmt.InitMethod = fnDef
			} else {
				stmt.Methods = append(stmt.Methods, fnDef)
			}
		}
	}
	if len(p.controlStack) > 0 {
		p.controlStack = p.controlStack[:len(p.controlStack)-1]
	}
	return stmt
}

func (p *Parser) parseImportStatement() ast.Statement {
	stmt := &ast.ImportStatement{Token: p.currToken}

	if !p.expectPeek(token.STRING) {
		p.errors = append(p.errors, "expected file path string after 'import'")
		return nil
	}

	importPath := p.currToken.Literal

	// Check if this is a grimoire-only import (single name starting with uppercase)
	if !strings.Contains(importPath, "/") && !strings.Contains(importPath, ".") &&
		len(importPath) > 0 && importPath[0] >= 'A' && importPath[0] <= 'Z' {
		// This is a grimoire name import like import "HelloWorld"
		// We'll treat it as a selective import where the evaluator will search for the grimoire
		stmt.ClassName = &ast.Identifier{
			Token: p.currToken,
			Value: importPath,
		}
		// FilePath will be empty, signaling to search for this grimoire
		stmt.FilePath = &ast.StringLiteral{
			Token: p.currToken,
			Value: "", // Empty to indicate grimoire search
		}
	} else {
		// Check if the import path ends with a dot notation for selective imports
		// We need to check if the LAST dot represents a grimoire/spell selection
		lastDotIndex := strings.LastIndex(importPath, ".")
		if lastDotIndex != -1 && lastDotIndex < len(importPath)-1 {
			potentialName := importPath[lastDotIndex+1:]

			// First check if this is a file extension (like .crl)
			// Known file extensions should not be treated as selective imports
			knownExtensions := []string{"crl", "crln"}
			isFileExtension := slices.Contains(knownExtensions, potentialName)

			if isFileExtension {
				// This is a file path with extension, not a selective import
				stmt.FilePath = &ast.StringLiteral{
					Token: p.currToken,
					Value: importPath,
				}
			} else {
				// Check if the part after the last dot is a valid identifier (grimoire or spell name)
				// It should start with a letter and contain only alphanumeric characters and underscores
				isValidIdentifier := len(potentialName) > 0 &&
					((potentialName[0] >= 'A' && potentialName[0] <= 'Z') ||
						(potentialName[0] >= 'a' && potentialName[0] <= 'z') ||
						potentialName[0] == '_')

				if isValidIdentifier {
					// Check if it's a valid identifier throughout
					allValidChars := true
					for _, ch := range potentialName {
						if !((ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') ||
							(ch >= '0' && ch <= '9') || ch == '_') {
							allValidChars = false
							break
						}
					}

					if allValidChars {
						// This looks like a selective import: "module/path.Name" or "module/path.spell_name"
						modulePath := importPath[:lastDotIndex]
						stmt.FilePath = &ast.StringLiteral{
							Token: p.currToken,
							Value: modulePath, // The module path without the name
						}
						stmt.ClassName = &ast.Identifier{
							Token: p.currToken,
							Value: potentialName, // The specific grimoire or spell name
						}
					} else {
						// Regular import path with non-identifier after dot
						stmt.FilePath = &ast.StringLiteral{
							Token: p.currToken,
							Value: importPath,
						}
					}
				} else {
					// Regular import path that happens to have dots
					stmt.FilePath = &ast.StringLiteral{
						Token: p.currToken,
						Value: importPath,
					}
				}
			}
		} else {
			stmt.FilePath = &ast.StringLiteral{
				Token: p.currToken,
				Value: importPath,
			}
		}
	}

	if p.peekTokenIs(token.AS) {
		p.nextToken()
		if !p.expectPeek(token.IDENT) {
			p.errors = append(p.errors, "expected alias name after 'as'")
			return nil
		}
		stmt.Alias = &ast.Identifier{
			Token: p.currToken,
			Value: p.currToken.Literal,
		}
	}

	return stmt
}

func (p *Parser) parseStringInterpolationLiteral() ast.Expression {
	raw := p.currToken.Literal

	si := &ast.StringInterpolation{
		Token: p.currToken,
		Parts: []ast.StringPart{},
	}

	var currentText strings.Builder
	i := 0
	for i < len(raw) {
		ch := raw[i]

		if ch == 0 && i+1 < len(raw) && raw[i+1] == '$' { // lexer marks an escaped \$
			currentText.WriteByte('$')
			i += 2
			continue
		}
		if ch == '$' && i+1 < len(raw) && raw[i+1] == '{' {
			if currentText.Len() > 0 {
				si.Parts = append(si.Parts, &ast.StringText{Value: currentText.String()})
				currentText.Reset()
			}

			exprStart := i + 2
			braceDepth := 1
			exprEnd := exprStart
			formatSpecStart := -1

			for exprEnd < len(raw) && braceDepth > 0 {
				if raw[exprEnd] == '{' {
					braceDepth++
				} else if raw[exprEnd] == '}' {
					braceDepth--
					if braceDepth == 0 {
						break
					}
				} else if raw[exprEnd] == ':' && braceDepth == 1 {
					formatSpecStart = exprEnd
				}
				exprEnd++
			}

			if braceDepth > 0 {
				p.errors = append(p.errors, "Unclosed brace in string interpolation")
				return si
			}

			var exprStr string
			var formatSpec string

			if formatSpecStart != -1 {
				exprStr = raw[exprStart:formatSpecStart]
				formatSpec = raw[formatSpecStart+1 : exprEnd]
			} else {
				exprStr = raw[exprStart:exprEnd]
			}

			expr := p.parseStringInterpolationExpression(exprStr)

			stringExpr := &ast.StringExpr{Expr: expr}

			if formatSpec != "" {
				parseFormatSpec(stringExpr, formatSpec)
			}

			si.Parts = append(si.Parts, stringExpr)
			i = exprEnd + 1
		} else {
			currentText.WriteByte(ch)
			i++
		}
	}

	if currentText.Len() > 0 {
		si.Parts = append(si.Parts, &ast.StringText{Value: currentText.String()})
	}

	return si
}

func parseFormatSpec(se *ast.StringExpr, spec string) {
	se.FormatSpec = spec

	i := 0
	if i+1 < len(spec) && (spec[i+1] == '<' || spec[i+1] == '>' || spec[i+1] == '^') {
		se.FillChar = spec[i]
		se.Alignment = spec[i+1]
		i += 2
	} else if i < len(spec) && (spec[i] == '<' || spec[i] == '>' || spec[i] == '^') {
		se.FillChar = ' '
		se.Alignment = spec[i]
		i++
	}

	widthStart := i
	for i < len(spec) && isDigit(spec[i]) {
		i++
	}
	if i > widthStart {
		width, _ := strconv.Atoi(spec[widthStart:i])
		se.Width = width
	}

	if i < len(spec) && spec[i] == '.' {
		i++
		precStart := i
		for i < len(spec) && isDigit(spec[i]) {
			i++
		}
		if i > precStart {
			prec, _ := strconv.Atoi(spec[precStart:i])
			se.Precision = prec
		}
	}
}

func (p *Parser) parseMainStatement() ast.Statement {
	stmt := &ast.MainStatement{Token: p.currToken}

	if !p.expectPeek(token.COLON) {
		p.errors = append(p.errors, "expected ':' after 'main'")
		return nil
	}

	// Handle newline after colon
	if p.peekTokenIs(token.NEWLINE) {
		p.nextToken() // consume the newline
	}

	// Expect indented block
	if !p.peekTokenIs(token.INDENT) {
		p.errors = append(p.errors, "expected indented block after 'main:'")
		return nil
	}

	p.nextToken() // Move to INDENT token
	p.nextToken() // Move past INDENT to first statement token
	stmt.Body = p.parseBlockStatement()
	return stmt
}

func (p *Parser) parseStringInterpolationExpression(exprStr string) ast.Expression {
	l := lexer.New(exprStr)
	subParser := New(l)
	program := subParser.ParseProgram()

	if len(program.Statements) == 1 {
		if es, ok := program.Statements[0].(*ast.ExpressionStatement); ok {
			return es.Expression
		}
	}
	return nil
}

func isDigit(ch byte) bool {
	return ch >= '0' && ch <= '9'
}

func (p *Parser) parseGlobalStatement() ast.Statement {
	return &ast.GlobalStatement{Token: p.currToken, Names: p.parseNameList()}
}

// parseNameList parses "a, b, c" after a global/nonlocal keyword.
func (p *Parser) parseNameList() []*ast.Identifier {
	var names []*ast.Identifier
	for {
		if !p.expectPeek(token.IDENT) {
			return names
		}
		names = append(names, &ast.Identifier{Token: p.currToken, Value: p.currToken.Literal})
		if !p.peekTokenIs(token.COMMA) {
			return names
		}
		p.nextToken()
	}
}

func (p *Parser) parseWithStatement() ast.Statement {
	stmt := &ast.WithStatement{Token: p.currToken}

	// autoclose <expression> as <variable>:
	if !p.expectPeek(token.IDENT) && !p.currTokenIs(token.LPAREN) {
		return nil
	}

	// Parse the expression (e.g., open("file.txt", "r"))
	stmt.Expression = p.parseExpression(LOWEST)

	// Optional "as name": `autoclose lock:` needs no binding.
	if p.peekTokenIs(token.AS) {
		p.nextToken()
		if !p.expectPeek(token.IDENT) {
			return nil
		}
		stmt.Variable = &ast.Identifier{Token: p.currToken, Value: p.currToken.Literal}
	}

	// Expect colon
	if !p.expectPeek(token.COLON) {
		return nil
	}

	// Expect newline and indent
	if !p.expectPeek(token.NEWLINE) {
		return nil
	}
	if !p.expectPeek(token.INDENT) {
		return nil
	}

	// Parse the body
	stmt.Body = p.parseBlockStatement()

	return stmt
}

func (p *Parser) parseUnpackStatement(left ast.Expression) *ast.UnpackStatement {
	// Handle unpack operator: a, b <- [1, 2, 3]
	// The left side should be a tuple of variables
	stmt := &ast.UnpackStatement{
		Token: p.currToken,
		Value: nil,
	}

	// Convert left expression to list of variables
	if tuple, ok := left.(*ast.TupleLiteral); ok {
		stmt.Variables = tuple.Elements
	} else {
		// Single variable
		stmt.Variables = []ast.Expression{left}
	}

	// Parse the right side (value being unpacked)
	p.nextToken()
	stmt.Value = p.parseExpression(LOWEST)

	return stmt
}

// parseBody parses what follows a block-opening ':' (currToken): either an
// indented block, or a single statement on the same line.
func (p *Parser) parseBody() *ast.BlockStatement {
	if p.peekTokenIs(token.NEWLINE) {
		p.nextToken()
		if !p.peekTokenIs(token.INDENT) {
			p.addErrorWithToken("expected an indented block", p.peekToken)
			return &ast.BlockStatement{Token: p.currToken}
		}
		p.nextToken() // INDENT
		p.nextToken() // first statement
		return p.parseBlockStatement()
	}
	p.nextToken()
	return &ast.BlockStatement{Token: p.currToken, Statements: []ast.Statement{p.parseStatement()}}
}

// parseLoopElse parses an optional "else:" clause after a for or while body.
func (p *Parser) parseLoopElse() *ast.BlockStatement {
	if !p.peekTokenIs(token.ELSE) {
		return nil
	}
	p.nextToken()
	if !p.expectPeek(token.COLON) {
		return nil
	}
	return p.parseBody()
}

// parseConditionalExpression parses "consequence if condition else alternative".
func (p *Parser) parseConditionalExpression(consequence ast.Expression) ast.Expression {
	expr := &ast.ConditionalExpression{Token: p.currToken, Consequence: consequence}
	p.nextToken()
	expr.Condition = p.parseExpression(TERNARY)
	if !p.expectPeek(token.ELSE) {
		return nil
	}
	p.nextToken()
	expr.Alternative = p.parseExpression(TERNARY - 1) // right-associative
	return expr
}
