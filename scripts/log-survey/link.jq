# Decode the trusted fields of a linked log unit. Linked logs arrive on the
# worker's stdin as raw lines, never as arguments, and become record arrays
# like the log's own. A meta file that is not JSON binds null.
def _survey_records: [.[] | try fromjson catch empty | select(type == "object")];
def _survey_linked($field): [.[$field][]? | _survey_records];
def _survey_meta: if .meta == null then null else .meta | try fromjson catch null end;
