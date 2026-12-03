package main

import "testing"

func TestValidateListenSecurity(t *testing.T) {
	tests := []struct {
		addr string
		key  string
		want bool
	}{
		{"127.0.0.1:8080", "", false},
		{"localhost:8080", "", false},
		{"[::1]:8080", "", false},
		{"0.0.0.0:8080", "", true},
		{":8080", "", true},
		{"[::]:8080", "", true},
		{"192.168.1.10:8080", "", true},
		{"0.0.0.0:8080", " memory-key ", false},
		{"127.0.0.1:8080", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.addr+"/key="+tt.key, func(t *testing.T) {
			err := validateListenSecurity(tt.addr, tt.key, "admin-key")
			if (err != nil) != tt.want {
				t.Fatalf("validateListenSecurity(%q, %q) error = %v, want error %t", tt.addr, tt.key, err, tt.want)
			}
		})
	}
}
