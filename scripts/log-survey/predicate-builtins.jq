# Shadow public I/O and invocation metadata before defining caller filters.
# The classifier catches these failures like ordinary jq runtime errors.
def input: error("unavailable");
def inputs: error("unavailable");
def debug: error("unavailable");
def debug(messages): error("unavailable");
def stderr: error("unavailable");
def halt: error("unavailable");
def halt_error: error("unavailable");
def halt_error(code): error("unavailable");
def input_filename: error("unavailable");
def input_line_number: error("unavailable");
def modulemeta: error("unavailable");
def get_search_list: error("unavailable");
def get_jq_origin: error("unavailable");
def get_prog_origin: error("unavailable");
def env: error("unavailable");
