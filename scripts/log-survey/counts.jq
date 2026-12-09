# Each trusted unit has the rendered kind of its record. The worker sends one
# of five tokens per unit and filter, grouped by unit. It cannot supply kind labels
# or counts. Validate the entire stream before emitting the first line.
def lines:
  if . == "" then []
  elif endswith("\n") then split("\n")[:-1]
  else error("unterminated line")
  end;

($units | lines) as $kinds
| reduce lines[] as $token ({index: 0, counts: {}};
    if (.index >= ($kinds | length) * $filters) or
       (["true", "false", "null", "other", "error"] | index($token) == null)
    then error("invalid worker token")
    else
      ($kinds[(.index / $filters) | floor]) as $kind
      | ((.index % $filters) | tostring) as $filter
      | .counts[$filter][$kind][$token] += 1
      | .index += 1
    end)
| if .index != ($kinds | length) * $filters then error("missing worker token")
  elif .index == 0 then empty
  else
    .counts as $counts
    | ($kinds | group_by(.) | sort_by(-length) | map({kind: .[0], units: length})) as $groups
    | range($filters) as $filter
    | "--\($heading) \($filter + 1)",
      ($groups[] | . as $group
       | $counts[$filter | tostring][$group.kind]
       | "\(.true // 0) of \($group.units) \($group.kind) (false \(.false // 0), null \(.null // 0), other \(.other // 0), error \(.error // 0))")
  end
