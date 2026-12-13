package main

import "testing"

func TestParseWindowState(t *testing.T) {
	tests := []struct {
		name string
		out  string
		want WindowState
	}{
		{
			name: "reading, status bar hidden",
			out: "  mCurrentFocus=Window{be275e u0 cz.albatros.palmknihy/cz.albatros.palmknihy.MainActivity}\n" +
				"        InsetsSource type=ITYPE_STATUS_BAR frame=[0,0][1264,51] visible=false insetsRoundedCornerFrame=false\n",
			want: WindowState{Focus: "cz.albatros.palmknihy"},
		},
		{
			name: "library, status bar shown",
			out: "  mCurrentFocus=Window{be275e u0 cz.albatros.palmknihy/cz.albatros.palmknihy.MainActivity}\n" +
				"        InsetsSource type=ITYPE_STATUS_BAR frame=[0,0][1264,51] visible=true insetsRoundedCornerFrame=false\n",
			want: WindowState{Focus: "cz.albatros.palmknihy", StatusBar: 51},
		},
		{
			name: "launcher",
			out:  "  mCurrentFocus=Window{27d60cd u0 com.android.launcher3/com.android.launcher3.uioverrides.QuickstepLauncher}\n",
			want: WindowState{Focus: "com.android.launcher3"},
		},
		{
			name: "nothing focused",
			out:  "  mCurrentFocus=null\n",
			want: WindowState{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseWindowState(tt.out); got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}
