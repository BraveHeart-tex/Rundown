def _survey_block_text($agent):
  (if $agent == "claude" then
     .content
     | if type == "array" then
         [.[] | objects | select(.type == "text") | .text | strings]
         | select(length > 0) | join("\n")
       else strings
       end
   else empty
   end)
  // (.text | strings)
  // "";
