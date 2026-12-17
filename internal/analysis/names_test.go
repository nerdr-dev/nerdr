package analysis

import "testing"

func TestDeclares(t *testing.T) {
	for _, tc := range []struct {
		file, line, name string
		decl, local      bool
	}{
		{"a.ts", "export function helper() { return 1; }", "helper", true, false},
		{"a.ts", "export default async function main() {", "main", true, false},
		{"a.ts", "export default abstract class A {}", "A", true, false},
		{"a.ts", "export const lagTypetHttp = <K extends ApiKontrakt>(urls: Record<keyof K, string>) => ({", "lagTypetHttp", true, false},
		{"a.ts", "export const lagTypetHttp = <K extends ApiKontrakt>(urls: Record<keyof K, string>) => ({", "ApiKontrakt", false, false},
		{"a.ts", "export type ApiKontrakt = Record<string, Endepunkt>;", "ApiKontrakt", true, false},
		{"a.ts", "type Resolver<E> = HttpResponseResolver<PathParams>;", "Resolver", true, false},
		{"a.ts", "    get: <N extends NavnMed<K, 'GET'>>(navn: N) => http.get(urls[navn]),", "get", true, false},
		{"a.ts", "  const x = helper();", "x", true, true},
		{"a.ts", "  const { data, error: feil } = useQuery();", "feil", true, true},
		{"a.ts", "  const { data, error: feil } = useQuery();", "error", false, false},
		{"a.ts", "  const { svar: { data } } = useQuery();", "data", true, true},
		{"a.ts", "  for (const item of items) {", "item", true, true},
		{"a.ts", "  async load(id: string, cb: () => void): Promise<void> {", "load", true, false},
		{"a.ts", "import { type PathParams, http } from 'msw';", "PathParams", false, false},
		{"a.ts", "  type PathParams,", "PathParams", false, false},
		{"a.ts", "describe('helper', () => {", "describe", false, false},
		{"a.ts", "it('helps', function () {", "it", false, false},
		{"a.ts", "  if (helper(x)) {", "helper", false, false},
		{"a.ts", "  return helper(x);", "helper", false, false},
		{"a.ts", "const størrelse = 1;", "størrelse", true, false},
		{"a.go", "func (m *Model) jumpTo(file string, line int) tea.Cmd {", "jumpTo", true, false},
		{"a.go", "func clamp(v, lo, hi int) int {", "clamp", true, false},
		{"a.go", "\tif cmd, ok := m.jumpToSelected(); ok {", "ok", true, true},
		{"a.go", "\tif cmd, ok := m.jumpToSelected(); ok {", "jumpToSelected", false, false},
		{"a.go", "\tfor helper(x) {", "helper", false, false},
		{"a.go", "\tnode struct {", "node", true, false},
		{"a.py", "    async def fetch(self, url):", "fetch", true, false},
		{"a.py", "LIMIT: int = 3", "LIMIT", true, false},
		{"a.py", "LIMIT == 3", "LIMIT", false, false},
		{"a.rs", "pub(crate) fn parse(s: &str) -> Ast {", "parse", true, false},
		{"A.java", "    public static List<String> names(int n) {", "names", true, false},
		{"A.java", "    return new Names(3) {", "Names", false, false},
		{"a.cpp", "int Foo::bar(int x) const {", "bar", true, false},
		{"a.h", "#define MAX_LEN 10", "MAX_LEN", true, false},
		{"a.kt", "    launch(scope) {", "launch", false, false},
		{"a.md", "type helper is", "helper", false, false},
	} {
		decl, local := Declares(tc.file, tc.line, tc.name)
		if decl != tc.decl || local != tc.local {
			t.Errorf("%s %q of %q: %v, %v", tc.name, tc.line, tc.file, decl, local)
		}
	}
}

func TestWordsAreWhole(t *testing.T) {
	if HasWord("småhelper(x)", "helper") || !HasWord("a.helper(x)", "helper") || !HasWord("$helper.x", "$helper") {
		t.Fatal("a name is a whole word, of any letters")
	}
}
