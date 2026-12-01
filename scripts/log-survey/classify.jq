def classify(predicate):
  try (
    reduce (predicate | if . == true then "true"
                        elif . == false then "false"
                        elif . == null then "null"
                        else "other" end) as $token
      ({seen: false, token: "other"};
       {seen: true, token: (if .seen then "other" else $token end)})
    | .token
  ) catch "error";
