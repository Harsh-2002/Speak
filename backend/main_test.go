package main

import "testing"

func TestRomanizeMayaText(t *testing.T) {
	engine := newMayaRomanizer()
	if engine == nil {
		t.Fatal("Maya romanizer failed to initialize")
	}
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "mixed Hindi-English example",
			in:   "कल Nivra का release check करना",
			want: "Kal Nivra ka release check karna",
		},
		{
			name: "english passthrough",
			in:   "The EMI for your home loan is due by 12 October 2024.",
			want: "The EMI for your home loan is due by 12 October 2024.",
		},
		{
			name: "punctuation and digits",
			in:   "यह एक परीक्षण है, 2024।",
			want: "Yah ek parikshan hai, 2024.",
		},
		{
			name: "maya hindi native mode",
			in:   "पैंतालीस एमजी रोड अंधेरी ईस्ट मुंबई",
			want: "Paintalis emji road andheri east mumbai",
		},
		{
			name: "maya hinglish mixed mode",
			in:   "पैंतालीस mg road अंधेरी east मुंबई",
			want: "Paintalis mg road andheri east mumbai",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := romanizeMayaText(test.in, engine); got != test.want {
				t.Fatalf("romanizeMayaText(%q) = %q, want %q", test.in, got, test.want)
			}
		})
	}
}

func TestResolveMayaMode(t *testing.T) {
	tests := []struct {
		language string
		want     mayaMode
	}{
		{language: "", want: mayaMode{Language: "hi", Style: "style: native"}},
		{language: "auto", want: mayaMode{Language: "hi", Style: "style: native"}},
		{language: "hi", want: mayaMode{Language: "hi", Style: "style: native"}},
		{language: "en", want: mayaMode{Language: "hi", Style: "style: native"}},
		{language: "hinglish", want: mayaMode{Language: "hi", Style: "style: mixed"}},
		{language: "fr", want: mayaMode{Language: "hi", Style: "style: native"}},
	}
	for _, test := range tests {
		if got := resolveMayaMode(test.language); got != test.want {
			t.Errorf("resolveMayaMode(%q) = %+v, want %+v", test.language, got, test.want)
		}
	}
}

func TestValidCohereLanguage(t *testing.T) {
	for _, language := range []string{"", "auto", "en", "fr", "ar"} {
		if !validCohereLanguage(language) {
			t.Errorf("validCohereLanguage(%q) = false, want true", language)
		}
	}
	for _, language := range []string{"hi", "hinglish", "bogus"} {
		if validCohereLanguage(language) {
			t.Errorf("validCohereLanguage(%q) = true, want false", language)
		}
	}
}
