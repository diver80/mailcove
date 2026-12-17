package nativeui

import "time"

// clockNow is the UI's notion of "now". Documentation renders (screenshots,
// tour video) pin it to a fixed time of day so their output is reproducible;
// everything else uses the wall clock.
var clockNow = time.Now
