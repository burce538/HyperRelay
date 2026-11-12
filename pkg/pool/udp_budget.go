package pool

// One process-wide budget covers retained application packets and additional
// native batch receive storage. The original 128 MiB limit is unchanged.
var UDPProcessBudget = NewByteBudget(128 * 1024 * 1024)
