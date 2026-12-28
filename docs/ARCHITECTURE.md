### Literal-string source token budgeting

The syntax lexer applies `MaxTokenBytes` to the complete source representation
of a literal string, including its opening and closing parentheses, escaped
bytes, octal digits, and line-continuation bytes. The closing delimiter is
checked before returning the decoded payload so empty strings and strings
that cross the limit only at the final delimiter cannot bypass the bound.
