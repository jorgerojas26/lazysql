package components

import (
	"fmt"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/jorgerojas26/lazysql/app"
)

func newTreeSearchTestTree() *Tree {
	tree := NewTree("", nil, nil)
	tree.SetFocusFunc(nil)
	tree.GetRoot().SetChildren(buildTwoDatabaseTreeWithSameTableName().GetRoot().GetChildren())
	tree.CollapseAll()
	return tree
}

func TestTreeSearchFuzzyObjectName(t *testing.T) {
	for _, query := range []string{"uspo", "USPO", "UsPo", " uspo "} {
		t.Run(query, func(t *testing.T) {
			tree := NewTree("", nil, nil)
			tree.SetFocusFunc(nil)
			posts := tview.NewTreeNode("[green]user_posts").SetReference("db.tables.user_posts")
			tree.GetRoot().AddChild(posts)
			tree.GetRoot().AddChild(tview.NewTreeNode("orders"))

			tree.Filter.SetText(query)
			if len(tree.state.searchFoundNodes) != 1 || tree.state.searchFoundNodes[0] != posts {
				t.Fatalf("query %q: expected user_posts, got %d results", query, len(tree.state.searchFoundNodes))
			}
			tree.Filter.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, 0), func(tview.Primitive) {})
			if tree.GetCurrentNode() != posts || tree.FoundNodeCountInput.GetText() != "[1/1]" {
				t.Fatal("fuzzy search did not select user_posts with counter [1/1]")
			}
		})
	}
}

func TestTreeSearchFuzzyRankingPreservesTreeOrderForTies(t *testing.T) {
	tree := NewTree("", nil, nil)
	tree.SetFocusFunc(nil)
	nodes := []*tview.TreeNode{
		tview.NewTreeNode("user_posts_archive"),
		tview.NewTreeNode("user_posts"),
		tview.NewTreeNode("user_ports"),
	}
	tree.GetRoot().SetChildren(nodes)
	tree.Filter.SetText("uspo")
	want := []*tview.TreeNode{nodes[1], nodes[2], nodes[0]}
	if len(tree.state.searchFoundNodes) != len(want) {
		t.Fatalf("got %d results, want %d fuzzy matches", len(tree.state.searchFoundNodes), len(want))
	}
	for i, node := range want {
		if tree.state.searchFoundNodes[i] != node {
			t.Fatalf("result %d does not preserve fuzzy relevance and tree order for ties", i)
		}
	}
	if tree.GetCurrentNode() != want[0] {
		t.Fatal("initial focus is not on the best fuzzy match")
	}
}

func TestTreeSearchQualifiedFuzzyObjectNames(t *testing.T) {
	for _, testCase := range []struct {
		query string
		count int
	}{
		{query: "dbA.auth.uspo", count: 8},
		{query: "DBA.AUTH.USPO", count: 8},
		{query: "dbA.uspo", count: 16},
		{query: "auth uspo", count: 16},
		{query: "dbA.auth.user_posts", count: 4},
	} {
		t.Run(testCase.query, func(t *testing.T) {
			tree := NewTree("", nil, nil)
			tree.SetFocusFunc(nil)
			var want []*tview.TreeNode
			for _, dbName := range []string{"dbA", "dbB"} {
				database := tview.NewTreeNode(dbName)
				tree.GetRoot().AddChild(database)
				for _, schemaName := range []string{"auth", "billing"} {
					schema := tview.NewTreeNode(schemaName)
					database.AddChild(schema)
					for _, sectionName := range []string{"tables", "views", "functions", "procedures"} {
						section := tview.NewTreeNode(sectionName)
						schema.AddChild(section)
						for _, name := range []string{"user_posts", "user_posts_archive", "orders"} {
							node := tview.NewTreeNode(name).SetReference(fmt.Sprintf("%s.%s.%s.%s", dbName, schemaName, sectionName, name))
							section.AddChild(node)
							matchesDatabase := dbName == "dbA" || testCase.query == "auth uspo"
							matchesSchema := schemaName == "auth" || testCase.query == "dbA.uspo"
							matchesName := name == "user_posts" || (name == "user_posts_archive" && testCase.query != "dbA.auth.user_posts")
							if matchesDatabase && matchesSchema && matchesName {
								want = append(want, node)
							}
						}
					}
				}
			}
			tree.Filter.SetText(testCase.query)
			if len(tree.state.searchFoundNodes) != testCase.count {
				t.Fatalf("got %d results, want %d", len(tree.state.searchFoundNodes), testCase.count)
			}
			found := make(map[*tview.TreeNode]bool)
			for _, node := range tree.state.searchFoundNodes {
				if found[node] {
					t.Fatalf("duplicate result %s", node.GetReference())
				}
				found[node] = true
			}
			for _, node := range want {
				if !found[node] {
					t.Errorf("missing result %s", node.GetReference())
				}
			}
		})
	}
}

func TestTreeSearchFilterUsesLatestQuery(t *testing.T) {
	tree := newTreeSearchTestTree()
	for range 20 {
		for _, query := range []string{"u", "us", "use", "user", "users", "dbA.users", "dbB.users"} {
			tree.Filter.SetText(query)
			wantCount := 2
			if query == "dbA.users" || query == "dbB.users" {
				wantCount = 1
			}
			found := tree.state.searchFoundNodes
			if len(found) != wantCount {
				t.Fatalf("query %q: got %d results, want %d", query, len(found), wantCount)
			}
			unique := make(map[*tview.TreeNode]bool)
			for _, node := range found {
				if unique[node] {
					t.Fatalf("query %q: duplicate result %s", query, node.GetReference())
				}
				unique[node] = true
			}
		}
	}

	found := tree.state.searchFoundNodes
	if found[0].GetReference() != "dbB.tables.users" {
		t.Fatalf("expected only dbB.tables.users for the latest query, got %s", found[0].GetReference())
	}
	tree.Filter.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, 0), func(tview.Primitive) {})
	if tree.GetCurrentNode() != found[0] || tree.state.currentFocusFoundNode != found[0] {
		t.Fatal("search focus does not point to the latest query's result")
	}
	if got := tree.FoundNodeCountInput.GetText(); got != "[1/1]" {
		t.Fatalf("counter = %q, want [1/1]", got)
	}
}

func TestTreeSearchNavigationExpandsAncestors(t *testing.T) {
	for _, direction := range []string{"next", "previous"} {
		t.Run(direction, func(t *testing.T) {
			tree := newTreeSearchTestTree()
			screen := tcell.NewSimulationScreen("UTF-8")
			if err := screen.Init(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(screen.Fini)
			tree.SetRect(0, 0, 80, 20)
			tree.Filter.SetText("users")
			tree.Filter.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, 0), func(tview.Primitive) {})
			found := tree.state.searchFoundNodes
			if len(found) != 2 {
				t.Fatalf("expected two users tables, got %d results", len(found))
			}
			tree.Draw(screen)

			for _, index := range []int{1, 0, 1} {
				tree.CollapseAll()
				key := 'n'
				if direction == "previous" {
					key = 'N'
				}
				tree.InputHandler()(tcell.NewEventKey(tcell.KeyRune, key, 0), func(tview.Primitive) {})
				target := found[index]
				tree.GetRoot().Walk(func(node, parent *tview.TreeNode) bool {
					if node == target && parent != nil && !parent.IsExpanded() {
						t.Error("result's parent remains collapsed after navigation")
					}
					return true
				})
				tree.Draw(screen)
				if tree.GetCurrentNode() != target {
					t.Fatalf("drawing lost focus on result %d (%s)", index+1, target.GetReference())
				}
				if got, want := tree.FoundNodeCountInput.GetText(), fmt.Sprintf("[%d/2]", index+1); got != want {
					t.Fatalf("counter = %q, want %q", got, want)
				}
			}
		})
	}
}

func TestTreeSearchNoMatchesAndClearResetState(t *testing.T) {
	for _, query := range []string{"no_match", ""} {
		t.Run(fmt.Sprintf("query=%q", query), func(t *testing.T) {
			tree := newTreeSearchTestTree()
			tree.Filter.SetText("users")
			tree.Filter.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, 0), func(tview.Primitive) {})
			tree.Filter.SetText(query)
			tree.Filter.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, 0), func(tview.Primitive) {})

			if len(tree.state.searchFoundNodes) != 0 || tree.state.currentFocusFoundNode != nil {
				t.Fatal("search without matches retained previous results or search focus")
			}
			wantCounter := "[0/0]"
			if query == "" {
				wantCounter = ""
			}
			if got := tree.FoundNodeCountInput.GetText(); got != wantCounter {
				t.Fatalf("counter = %q, want %q", got, wantCounter)
			}
			current := tree.GetCurrentNode()
			tree.goToNextFoundNode()
			tree.goToPreviousFoundNode()
			if tree.GetCurrentNode() != current {
				t.Fatal("navigation without matches changed the selected node")
			}
		})
	}
}

func TestTreeSearchRapidTypingOnLargeTree(t *testing.T) {
	tree := NewTree("", nil, nil)
	tree.SetFocusFunc(nil)
	root := tree.GetRoot()
	database := tview.NewTreeNode("dbA").SetReference("dbA")
	tables := tview.NewTreeNode("tables").SetReference("dbA.tables")
	root.AddChild(database)
	database.AddChild(tables)
	users := tview.NewTreeNode("users").SetReference("dbA.tables.users")
	tables.AddChild(users)
	for i := range 1000 {
		tables.AddChild(tview.NewTreeNode(fmt.Sprintf("user_profiles_%d", i)))
	}

	for range 20 {
		for _, query := range []string{"u", "us", "use", "user", "users", "dbA.users"} {
			tree.Filter.SetText(query)
		}
	}

	unique := make(map[*tview.TreeNode]bool)
	for _, node := range tree.state.searchFoundNodes {
		unique[node] = true
	}
	t.Logf("query=%q results=%d unique=%d expected=1", tree.Filter.GetText(), len(tree.state.searchFoundNodes), len(unique))
	if len(tree.state.searchFoundNodes) != 1 || tree.state.searchFoundNodes[0] != users {
		t.Fatalf("expected only the users table, got %d results (%d unique)", len(tree.state.searchFoundNodes), len(unique))
	}
}

func TestTreeSearchEscapeClearsActiveResults(t *testing.T) {
	tree := newTreeSearchTestTree()
	tree.Filter.SetText("users")
	tree.Filter.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, 0), func(tview.Primitive) {})
	tree.Filter.SetText("dbA.users")
	tree.Filter.InputHandler()(tcell.NewEventKey(tcell.KeyEscape, 0, 0), func(tview.Primitive) {})

	if tree.Filter.GetText() != "" || tree.FoundNodeCountInput.GetText() != "" {
		t.Fatal("escape did not clear the search text and result counter")
	}
	if len(tree.state.searchFoundNodes) != 0 || tree.state.currentFocusFoundNode != nil {
		t.Fatal("escape left active search results or search focus")
	}
}

func TestTreeSearchRankingPreservesTreeOrderForTies(t *testing.T) {
	tree := NewTree("", nil, nil)
	tree.SetFocusFunc(nil)
	var exact, prefixes []*tview.TreeNode
	for i := range 30 {
		database := tview.NewTreeNode(fmt.Sprintf("database_%d", i))
		tree.GetRoot().AddChild(database)
		archive := tview.NewTreeNode("users_archive")
		database.AddChild(archive)
		users := tview.NewTreeNode("users")
		database.AddChild(users)
		exact = append(exact, users)
		prefixes = append(prefixes, archive)
	}

	tree.Filter.SetText("users")
	expected := append(exact, prefixes...)
	if len(tree.state.searchFoundNodes) != len(expected) {
		t.Fatalf("expected %d substring matches, got %d", len(expected), len(tree.state.searchFoundNodes))
	}
	for i, node := range expected {
		if tree.state.searchFoundNodes[i] != node {
			t.Fatalf("result %d does not preserve relevance and tree order for ties", i)
		}
	}
	if tree.GetCurrentNode() != exact[0] {
		t.Fatal("initial focus is not on the best match")
	}
}

func TestTreeSearchFuzzyCharactersMustBeInOrder(t *testing.T) {
	tree := NewTree("", nil, nil)
	tree.SetFocusFunc(nil)
	tree.GetRoot().AddChild(tview.NewTreeNode("user_posts"))
	tree.Filter.SetText("upso")
	if len(tree.state.searchFoundNodes) != 0 {
		t.Fatalf("upso matched user_posts: got %d results, want 0", len(tree.state.searchFoundNodes))
	}
}

func TestTreeSearchRanksResultsButNavigatesSpatially(t *testing.T) {
	tree := NewTree("", nil, nil)
	tree.SetFocusFunc(nil)
	nodes := []*tview.TreeNode{
		tview.NewTreeNode("a_user"),
		tview.NewTreeNode("user_profiles"),
		tview.NewTreeNode("user"),
	}
	tree.GetRoot().SetChildren(nodes)
	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(screen.Fini)
	tree.SetRect(0, 0, 80, 20)
	tree.Filter.SetText("user")
	tree.Filter.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, 0), func(tview.Primitive) {})
	tree.Draw(screen)
	ranked := []*tview.TreeNode{nodes[2], nodes[1], nodes[0]}
	if len(tree.state.searchFoundNodes) != len(ranked) {
		t.Fatalf("expected %d ranked results, got %d", len(ranked), len(tree.state.searchFoundNodes))
	}
	for i, node := range ranked {
		if tree.state.searchFoundNodes[i] != node {
			t.Fatalf("result %d is not ordered by relevance", i)
		}
	}
	if tree.GetCurrentNode() != ranked[0] || tree.FoundNodeCountInput.GetText() != "[1/3]" {
		t.Fatal("initial selection is not the most relevant result")
	}

	for _, key := range []rune{'n', 'n', 'n', 'p', 'p', 'p'} {
		currentIndex := -1
		for i, node := range nodes {
			if node == tree.GetCurrentNode() {
				currentIndex = i
			}
		}
		if currentIndex < 0 {
			t.Fatal("focus is not on a result")
		}
		delta := 1
		if key == 'p' {
			delta = -1
		}
		expectedIndex := (currentIndex + delta + len(nodes)) % len(nodes)
		expected := nodes[expectedIndex]
		tree.InputHandler()(tcell.NewEventKey(tcell.KeyRune, key, 0), func(tview.Primitive) {})
		tree.Draw(screen)
		if tree.GetCurrentNode() != expected {
			t.Fatalf("%c from %q: selected %q, want nearest result %q", key, stripColorTags(nodes[currentIndex].GetText()), stripColorTags(tree.GetCurrentNode().GetText()), stripColorTags(expected.GetText()))
		}
		for i, node := range ranked {
			if tree.state.searchFoundNodes[i] != node {
				t.Fatal("navigation changed the relevance order")
			}
			if node == expected {
				if got, want := tree.FoundNodeCountInput.GetText(), fmt.Sprintf("[%d/3]", i+1); got != want {
					t.Fatalf("counter = %q, want %q", got, want)
				}
			}
		}
	}
}

func TestTreeSearchNavigationStartsAtActualCursor(t *testing.T) {
	for _, testCase := range []struct {
		movement string
		key      rune
		want     int
	}{
		{movement: "j", key: 'n', want: 2},
		{movement: "j", key: 'p', want: 0},
		{movement: "jj", key: 'n', want: 0},
		{movement: "jj", key: 'p', want: 0},
		{movement: "jjk", key: 'n', want: 2},
		{movement: "jjk", key: 'p', want: 0},
	} {
		t.Run(fmt.Sprintf("%s/%c", testCase.movement, testCase.key), func(t *testing.T) {
			tree := NewTree("", nil, nil)
			tree.SetFocusFunc(nil)
			nodes := []*tview.TreeNode{
				tview.NewTreeNode("users"),
				tview.NewTreeNode("orders"),
				tview.NewTreeNode("user_profiles"),
			}
			tree.GetRoot().SetChildren(nodes)
			screen := tcell.NewSimulationScreen("UTF-8")
			if err := screen.Init(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(screen.Fini)
			tree.SetRect(0, 0, 80, 20)
			tree.Filter.SetText("user")
			tree.Filter.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, 0), func(tview.Primitive) {})
			tree.Draw(screen)

			for _, key := range testCase.movement {
				tree.InputHandler()(tcell.NewEventKey(tcell.KeyRune, key, 0), func(tview.Primitive) {})
				tree.Draw(screen)
			}
			tree.InputHandler()(tcell.NewEventKey(tcell.KeyRune, testCase.key, 0), func(tview.Primitive) {})
			tree.Draw(screen)
			if tree.GetCurrentNode() != nodes[testCase.want] {
				t.Fatalf("%c selected %q, want %q", testCase.key, stripColorTags(tree.GetCurrentNode().GetText()), stripColorTags(nodes[testCase.want].GetText()))
			}
		})
	}
}

func TestTreeSearchRanksContiguousMatchesAheadOfFuzzy(t *testing.T) {
	for _, query := range []string{"user", "USER", "UsEr", " user "} {
		t.Run(query, func(t *testing.T) {
			tree := NewTree("", nil, nil)
			tree.SetFocusFunc(nil)
			for _, name := range []string{"[green]UserProfiles", "BusinessProgram", "app_user_roles", "superuser", "users", "us_ers"} {
				tree.GetRoot().AddChild(tview.NewTreeNode(name))
			}
			nodes := tree.GetRoot().GetChildren()
			want := []*tview.TreeNode{nodes[4], nodes[0], nodes[3], nodes[2], nodes[5], nodes[1]}
			tree.Filter.SetText(query)
			if len(tree.state.searchFoundNodes) != len(want) {
				t.Fatalf("got %d results, want %d contiguous and fuzzy matches", len(tree.state.searchFoundNodes), len(want))
			}
			for i, node := range want {
				if tree.state.searchFoundNodes[i] != node {
					t.Fatalf("result %d is %q, want %q by relevance", i, tree.state.searchFoundNodes[i].GetText(), node.GetText())
				}
			}
		})
	}
}

func TestTreeSearchQualifiersMatchOnlyContiguousText(t *testing.T) {
	for _, schemaScoped := range []bool{false, true} {
		t.Run(fmt.Sprintf("schema=%t", schemaScoped), func(t *testing.T) {
			tree := NewTree("", nil, nil)
			tree.SetFocusFunc(nil)
			parent := tree.GetRoot()
			query := "user.users"
			if schemaScoped {
				parent = tview.NewTreeNode("catalog")
				tree.GetRoot().AddChild(parent)
				query = "catalog.user.users"
			}
			var expected *tview.TreeNode
			for _, name := range []string{"BusinessProgram", "UserData"} {
				ancestor := tview.NewTreeNode(name)
				parent.AddChild(ancestor)
				tables := tview.NewTreeNode("tables")
				ancestor.AddChild(tables)
				users := tview.NewTreeNode("users")
				tables.AddChild(users)
				if name == "UserData" {
					expected = users
				}
			}
			tree.Filter.SetText(query)
			if len(tree.state.searchFoundNodes) != 1 || tree.state.searchFoundNodes[0] != expected {
				t.Fatalf("query %q: expected only UserData's users table, got %d results", query, len(tree.state.searchFoundNodes))
			}
		})
	}
}

func TestTreeSearchEmptyPatternHasNoResults(t *testing.T) {
	for _, query := range []string{"...", "   ", "\t"} {
		t.Run(fmt.Sprintf("query=%q", query), func(t *testing.T) {
			tree := newTreeSearchTestTree()
			tree.Filter.SetText(query)
			if len(tree.state.searchFoundNodes) != 0 || tree.state.currentFocusFoundNode != nil {
				t.Fatal("empty pattern matched tree nodes")
			}
		})
	}
}

func TestTreeSearchQualifiedRankingIncludesAncestors(t *testing.T) {
	tree := NewTree("", nil, nil)
	tree.SetFocusFunc(nil)
	var nodes []*tview.TreeNode
	for _, name := range []string{"app_user", "users"} {
		database := tview.NewTreeNode(name)
		tree.GetRoot().AddChild(database)
		tables := tview.NewTreeNode("tables")
		database.AddChild(tables)
		users := tview.NewTreeNode("users")
		tables.AddChild(users)
		nodes = append(nodes, users)
	}

	tree.Filter.SetText("user.user")
	if len(tree.state.searchFoundNodes) != 2 || tree.state.searchFoundNodes[0] != nodes[1] || tree.state.searchFoundNodes[1] != nodes[0] {
		t.Fatal("qualified search does not rank the better ancestor match first")
	}
	if tree.GetCurrentNode() != nodes[1] {
		t.Fatal("initial focus ignores ancestor relevance")
	}
}

// treeChildNames returns the text of a node's direct children, in order.
func treeChildNames(node *tview.TreeNode) []string {
	names := make([]string, 0)
	for _, child := range node.GetChildren() {
		names = append(names, child.GetText())
	}
	return names
}

func sameNames(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// withFilterTreeOnSearch turns the opt-in tree filter on for one test and
// puts the previous setting back afterwards.
func withFilterTreeOnSearch(t *testing.T) {
	t.Helper()
	config := app.App.Config()
	previous := config.FilterTreeOnSearch
	config.FilterTreeOnSearch = true
	t.Cleanup(func() { config.FilterTreeOnSearch = previous })
}

func TestTreeSearchKeepsFullTreeUnlessFilteringIsConfigured(t *testing.T) {
	tree := NewTree("", nil, nil)
	tree.SetFocusFunc(nil)
	schemaA := tview.NewTreeNode("schema_a")
	schemaB := tview.NewTreeNode("schema_b")
	tree.GetRoot().AddChild(schemaA)
	tree.GetRoot().AddChild(schemaB)
	schemaA.AddChild(tview.NewTreeNode("example_1"))
	schemaA.AddChild(tview.NewTreeNode("what_im_looking_for"))
	schemaB.AddChild(tview.NewTreeNode("example1"))
	schemaB.AddChild(tview.NewTreeNode("unrelated"))

	if app.App.Config().FilterTreeOnSearch {
		t.Fatal("filter_tree_on_search defaults to on")
	}
	tree.Filter.SetText("exam")
	if !sameNames(treeChildNames(schemaA), []string{"example_1", "what_im_looking_for"}) {
		t.Fatalf("default search hid schema_a children: %v", treeChildNames(schemaA))
	}
	if !sameNames(treeChildNames(tree.GetRoot()), []string{"schema_a", "schema_b"}) {
		t.Fatalf("default search hid a schema: %v", treeChildNames(tree.GetRoot()))
	}
}

func TestTreeSearchFilterHidesNonMatchingNodesAndRestoresThem(t *testing.T) {
	withFilterTreeOnSearch(t)
	tree := NewTree("", nil, nil)
	tree.SetFocusFunc(nil)
	schemaA := tview.NewTreeNode("schema_a")
	schemaB := tview.NewTreeNode("schema_b")
	tree.GetRoot().AddChild(schemaA)
	tree.GetRoot().AddChild(schemaB)
	schemaA.AddChild(tview.NewTreeNode("example_1"))
	schemaA.AddChild(tview.NewTreeNode("example2"))
	schemaA.AddChild(tview.NewTreeNode("what_im_looking_for"))
	schemaB.AddChild(tview.NewTreeNode("example1"))
	schemaB.AddChild(tview.NewTreeNode("i_still_havent_found"))
	schemaB.AddChild(tview.NewTreeNode("example3"))

	tree.Filter.SetText("exam")
	if !sameNames(treeChildNames(schemaA), []string{"example_1", "example2"}) {
		t.Fatalf("schema_a = %v", treeChildNames(schemaA))
	}
	if !sameNames(treeChildNames(schemaB), []string{"example1", "example3"}) {
		t.Fatalf("schema_b = %v", treeChildNames(schemaB))
	}

	// A search with no matches leaves the full tree, rather than hiding it all.
	tree.Filter.SetText("zzz")
	if !sameNames(treeChildNames(schemaA), []string{"example_1", "example2", "what_im_looking_for"}) {
		t.Fatalf("no-match search hid schema_a: %v", treeChildNames(schemaA))
	}

	tree.Filter.SetText("exam")
	tree.Filter.SetText("")
	if !sameNames(treeChildNames(schemaA), []string{"example_1", "example2", "what_im_looking_for"}) {
		t.Fatalf("clearing the search did not restore schema_a: %v", treeChildNames(schemaA))
	}
	if !sameNames(treeChildNames(schemaB), []string{"example1", "i_still_havent_found", "example3"}) {
		t.Fatalf("clearing the search did not restore schema_b: %v", treeChildNames(schemaB))
	}
	if tree.state.childrenBeforeFilter != nil {
		t.Fatal("cleared search still remembers hidden children")
	}
}
