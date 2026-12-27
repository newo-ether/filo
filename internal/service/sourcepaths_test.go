package service

import "runtime"

func testGatewayAccount() string {
	if runtime.GOOS == "linux" {
		return "1001"
	}
	return "S-1-5-21-1-2-3-1001"
}
