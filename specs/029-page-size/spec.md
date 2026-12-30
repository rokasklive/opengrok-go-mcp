# Keep to page_size, and say when it is lowered

## Problem

`list_symbols` with `page_size: 5` returned 35 symbols, because it only limited the number of
files. A `page_size` of 500 was lowered to 100 without a warning. The contract says that
results never exceed `page_size`.

## Requirements

- **FR-001** A symbol list returns at most `page_size` symbols, counted after the kind filter.
  `next_cursor` continues with the rest, without gaps or duplicates.
- **FR-002** Symbols on the same line stay on one page. Only a line that defines more than
  `page_size` symbols exceeds the limit.
- **FR-003** `PAGE_SIZE_TRUNCATED` says how many symbols of these files are left, and
  `total_pages_is_minimum` is set, as in searches.
- **FR-004** Searches, symbol lists and file lists return `PAGE_SIZE_CAPPED` on the first page
  if the requested `page_size` is above the maximum.
- **FR-005** Cursors from before this change stay valid.
