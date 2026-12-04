const fs=require('fs');
const p='internal/ai/web_test.go';
let raw=fs.readFileSync(p,'utf8');
const eol=raw.includes('\r\n')?'\r\n':'\n';
let s=raw.replace(/\r\n/g,'\n');
function rep(old,neu,label){if(!s.includes(old)){console.error('missing',label);process.exit(1);}s=s.replace(old,neu);}
rep(
`	text, err := fetchDirectFetch(context.Background(), srv.URL, "text", 1, 100)
	if err != nil {
		t.Fatalf("fetchDirectFetch error: %v", err)
	}
	if !strings.Contains(text, "Halo & Hai") || !strings.Contains(text, "foo bar") {
		t.Fatalf("content salah: %q", text)
	}
	if strings.Contains(text, "<h1>") || strings.Contains(text, "call web_fetch again") {
		t.Fatalf("html/truncate marker tidak boleh ada: %q", text)
	}`,
`	out, err := fetchDirectFetch(context.Background(), srv.URL, "text", 1, 100)
	if err != nil {
		t.Fatalf("fetchDirectFetch error: %v", err)
	}
	text, _ := out["content"].(string)
	if !strings.Contains(text, "Halo & Hai") || !strings.Contains(text, "foo bar") {
		t.Fatalf("content salah: %q", text)
	}
	if strings.Contains(text, "<h1>") || strings.Contains(text, "call web_fetch again") {
		t.Fatalf("html/truncate marker tidak boleh ada: %q", text)
	}`,
'492');
rep(
`	text, err := fetchDirectFetch(context.Background(), srv.URL, "text", 1, 100)
	if err != nil {
		t.Fatalf("fetchDirectFetch latin1: %v", err)
	}
	if !strings.Contains(text, "café crème — naïve") {
		t.Fatalf("encoding latin1 rusak: %q", text)
	}`,
`	out, err := fetchDirectFetch(context.Background(), srv.URL, "text", 1, 100)
	if err != nil {
		t.Fatalf("fetchDirectFetch latin1: %v", err)
	}
	text, _ := out["content"].(string)
	if !strings.Contains(text, "café crème — naïve") {
		t.Fatalf("encoding latin1 rusak: %q", text)
	}`,
'665');
fs.writeFileSync(p,s.replace(/\n/g,eol));
console.log('ok');
