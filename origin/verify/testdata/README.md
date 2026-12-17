# Recordings from real Origins

Sessions recorded at real telescopes (`originctl -record FILE`,
`NIGHTGLASS_RECORD=FILE`), named after the firmware and what was done, e.g.
`fw1.5.6286-slew.jsonl`. `TestRecordings` runs every check over each
`*.jsonl` here and fails on a FAIL, so each recording pins the hardware's
behaviour that `originctl verify` confirmed.

A recording holds the site's latitude and longitude: strip or round them
before committing one if the site is private.
