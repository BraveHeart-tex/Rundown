# Input is trusted metadata: a rendered kind and one bucket list per --by.
($by | length) as $path_count
| ($ARGS.named.decisions | if . == null then null else split("\n")[:-1] end) as $tokens
| reduce (inputs | fromjson) as [$kind, $groups] ({index: 0, selected: false, counts: {}};
    if $tokens == null or $tokens[.index] == "true" then
      .selected = true
      | reduce range($path_count) as $group (.;
          reduce $groups[$group][] as $bucket (.;
            .counts[$group | tostring][$kind][$bucket] += 1))
    else .
    end
    | .index += 1)
| if $tokens != null and .index != ($tokens | length) then
    error("histogram unit count mismatch")
  else select(.selected)
  end
| range($path_count) as $group
| "--by \($group + 1)",
  (.counts[$group | tostring] // {} | to_entries | sort_by(.key)[] as $kind
   | $kind.value | to_entries | sort_by(.key)[]
   | "\(.value) \($kind.key) \(.key)")
