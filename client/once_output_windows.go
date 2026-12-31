package main

import "io"

func writeOnceReceipt(out io.Writer, data []byte) (int, error) {
	return out.Write(data)
}
