package storage

type Space struct {
	Available, Inodes     uint64
	InodesKnown, ReadOnly bool
}
