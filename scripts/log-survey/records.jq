def vocabulary_entry:
  "[A-Za-z0-9_-]+" as $name
  | "(?:\\[\\])*" as $arrays
  | "\($name)\($arrays)(?:\\.\($name)\($arrays))*" as $path
  | sub("\r$"; "") | gsub("^[ \t]+|[ \t]+$"; "")
  | select(length > 0 and (startswith("#") | not))
  | (capture("^(?<source>codex|claude)[ \t]+(?<entry>path|value)[ \t]+(?<path>\($path))(?:[ \t]+(?<value>\($name)))?$")
     // error("invalid vocabulary entry"))
  | if (.entry == "value") == (.value != null) then .
    else error("invalid vocabulary entry")
    end;

def vocabulary($agent):
  reduce (split("\n")[] | vocabulary_entry) as $entry ({paths: {}, values: {}};
    if $entry.source != $agent then .
    elif $entry.entry == "value" then
      .values[$entry.path][$entry.value] = $entry.value
    else
      # Numeric 0 denotes an array step. JSON encoding keeps it distinct from any key.
      [$entry.path | scan("[A-Za-z0-9_-]+|\\[\\]") | if . == "[]" then 0 else . end] as $steps
      | reduce range(1; ($steps | length) + 1) as $end (.;
          .paths[$steps[:$end] | tojson] = true)
    end);

def listed_kind($values; $path; $value):
  if ($value | type) == "string" then
    $values[$path][$value] // "<unlisted>"
  else "<unlisted>"
  end;

def optional_kind($values; $path):
  ($path | split(".")) as $keys
  | (try getpath($keys[:-1]) catch null)
  | objects | select(has($keys[-1]))
  | listed_kind($values; $path; .[$keys[-1]]);

def kind($agent; $values):
  [listed_kind($values; "type"; .type),
   (if $agent == "codex" then
      optional_kind($values; "payload.type"),
      optional_kind($values; "payload.item.type")
    else
      optional_kind($values; "subtype"),
      ([.message | objects | .content | arrays | .[] | objects | select(has("type"))
        | listed_kind($values; "message.content[].type"; .type)]
       | unique | select(length > 0) | join("+"))
    end)]
  | join(":");

def predicate_units($agent; $block):
  if $block == "" then .
  else
    (if $agent == "claude" then .message | objects | .content
     else .payload | objects | (.content, .output)
     end)
    | arrays | .[] | objects | select(.type == $block)
  end;

def render_path($paths):
  reduce .[] as $step ({prefix: [], label: ""};
    if .prefix == null then .
    else
      ($step | type == "number") as $array
      | .prefix += [if $array then 0 else $step end]
      | if $paths[.prefix | tojson] then
          if $array then .label += "[]"
          elif .label == "" then .label = $step
          else .label += "." + $step
          end
        else
          .prefix = null
          | .label = (if .label == "" then "{?}" else .label + ".{?}" end)
        end
    end)
  | .label;

def record_result($options):
  kind($options.agent; $options.vocab.values) as $kind
  | if $options.mode == "field" then
      ($options.field | split(".")) as $path
      | (try getpath($path[:-1]) catch null)
      | objects | {kind: $kind, has: has($path[-1])}
    elif $options.mode == "grep" then {kind: $kind}
    else
      {kind: $kind,
       paths: [paths(type != "object" and type != "array") as $path
               | ($path | render_path($options.vocab.paths)) + ":" + (getpath($path) | type)]
              | unique}
    end;

def render_groups($mode):
  group_by(.kind) | sort_by(-length) | .[]
  | if $mode == "field" then
      "\([.[] | select(.has)] | length) of \(length) \(.[0].kind)"
    else
      "\(length) \(.[0].kind)",
      (if $mode == "shape" then
         [.[].paths[]] | group_by(.) | sort_by(-length) | .[] | "    \(length) \(.[0])"
       else empty
       end)
    end;

$ARGS.named as $options
| if $options.mode == "vocabulary" then
    $options.vocabulary | vocabulary($options.agent)
  elif $options.mode == "where" then
    inputs | fromjson? | objects
    | kind($options.agent; $options.vocab.values) as $kind
    | predicate_units($options.agent; $options.block)
    | $kind + "\t" + tojson
  elif $options.mode == "grep" then
    [inputs | fromjson? | objects | record_result($options)] | render_groups("grep")
  else
    reduce inputs as $line ({records: 0, skipped: 0, results: []};
      ($line | fromjson? // null) as $record
      | if ($record | type) == "object" then
          .records += 1
          | if $options.mode == "tally" then .
            else .results += [$record | record_result($options)]
            end
        else .skipped += 1
        end)
    | (.results | render_groups($options.mode)),
      "Read \($options.logs) logs, \(.records) records, \(.skipped) skipped lines"
  end
