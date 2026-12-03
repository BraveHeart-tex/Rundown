# Match jq's comments, names, fields and string escapes. Scan interpolation as
# code. jq checks the full grammar after this check, with no log input.
def code_token:
  match("\\A(?:#[^\\n]*|[ \\t\\n]+|\\.\\.|[.$@]?[A-Za-z_][A-Za-z_0-9]*(?:::[A-Za-z_][A-Za-z_0-9]*)*|[\\s\\S])");

def string_token:
  match("\\A(?:\\\\[\\s\\S]|[^\\\\\"]+|\")");

def safe_source($rest; $stack):
  if $rest == "" then $stack == "" and test("\\S")
  else
    ($stack[0:1] == "\"") as $quoted
    | ($rest | if $quoted then string_token else code_token end) as $match
    | $match.string as $token
    | (if $quoted then
        if $token == "\"" then $stack[1:]
        elif $token == "\\(" then ")" + $stack
        else $stack
        end
      elif $token == "\"" then "\"" + $stack
      elif $token == "(" then ")" + $stack
      elif $token == "[" then "]" + $stack
      elif $token == "{" then "}" + $stack
      elif $token == ")" or $token == "]" or $token == "}" then
        if $token == $stack[0:1] then $stack[1:] else null end
      # Directives can load files at compile time. Internal jq names are
      # reserved because builtins does not enumerate them.
      elif ($token | test("^(import|include|module|\\$(__loc__|_survey_completion))$|^_|::")) and
           ($token | startswith("#") | not) then null
      else $stack
      end) as $next
    | if $next == null then false
      else safe_source($rest[$match.length:]; $next)
      end
  end;

safe_source(.; "")
