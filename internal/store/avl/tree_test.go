package avl

import (
	"math"
	"math/big"
	"math/rand"
	"sort"
	"testing"
)

// validate checks every structural and arithmetic invariant, independently of
// the implementation's refresh function, after additions, deletions and rotations.
func validate(t *testing.T, n *node, lo, hi *int64) (int, *big.Int, *big.Int) {
	t.Helper()
	if n == nil {
		return 0, new(big.Int), new(big.Int)
	}
	if (lo != nil && n.price <= *lo) || (hi != nil && n.price >= *hi) || n.quantity.Sign() <= 0 {
		t.Fatalf("invalid price level %d", n.price)
	}
	lh, lq, lv := validate(t, n.left, lo, &n.price)
	rh, rq, rv := validate(t, n.right, &n.price, hi)
	if lh-rh > 1 || rh-lh > 1 || n.height != 1+max(lh, rh) {
		t.Fatalf("bad AVL balance/height at %d: %d %d", n.price, lh, rh)
	}
	q := new(big.Int).Add(lq, rq)
	q.Add(q, &n.quantity)
	v := new(big.Int).Mul(&n.quantity, big.NewInt(n.price))
	v.Add(v, lv)
	v.Add(v, rv)
	if q.Cmp(&n.subtreeQuantity) != 0 || v.Cmp(&n.subtreeValue) != 0 {
		t.Fatalf("bad aggregate at %d", n.price)
	}
	return n.height, q, v
}

func TestRotations(t *testing.T) {
	for _, prices := range [][]int64{{30, 20, 10}, {10, 20, 30}, {30, 10, 20}, {10, 30, 20}} {
		var tr Tree
		for _, p := range prices {
			tr.Add(p, 2)
			validate(t, tr.root, nil, nil)
		}
		if tr.root.price != 20 {
			t.Fatalf("root=%d for %v", tr.root.price, prices)
		}
		for _, p := range prices {
			if !tr.Remove(p, 2) {
				t.Fatal("remove")
			}
			validate(t, tr.root, nil, nil)
		}
		if !tr.Empty() {
			t.Fatal("expected empty")
		}
	}
}

func TestDeleteTwoChildrenAndSharedPrice(t *testing.T) {
	var tr Tree
	for _, p := range []int64{20, 10, 30, 25, 40} {
		tr.Add(p, 3)
	}
	tr.Add(25, 7)
	if !tr.Remove(20, 3) || !tr.Remove(25, 2) {
		t.Fatal("remove failed")
	}
	if tr.Remove(25, 9) || tr.Remove(99, 1) {
		t.Fatal("invalid remove succeeded")
	}
	validate(t, tr.root, nil, nil)
	got, ok := tr.Quote(17, false)
	if !ok || got.Int64() != 440 {
		t.Fatalf("got %v %v; want 440", got, ok)
	} // 30+200+90+120
}

func TestExactAggregates(t *testing.T) {
	var tr Tree
	tr.Add(1, math.MaxInt64)
	tr.Add(1, math.MaxInt64)
	tr.Add(math.MaxInt64, math.MaxInt64)
	validate(t, tr.root, nil, nil)
	got, ok := tr.Quote(math.MaxInt64, false)
	if !ok || got.Int64() != math.MaxInt64 || !got.IsInt64() {
		t.Fatal(got, ok)
	}
	got, ok = tr.Quote(2, true)
	want := new(big.Int).Mul(big.NewInt(math.MaxInt64), big.NewInt(2))
	if !ok || got.Cmp(want) != 0 {
		t.Fatal(got, ok)
	}
	// Mutating the result must not mutate any tree aggregate.
	got.SetInt64(0)
	validate(t, tr.root, nil, nil)
	if !tr.Remove(1, math.MaxInt64) || !tr.Remove(1, math.MaxInt64) {
		t.Fatal("remove")
	}
	validate(t, tr.root, nil, nil)
}

func TestRandomizedAgainstSortedReference(t *testing.T) {
	r := rand.New(rand.NewSource(42))
	var tr Tree
	levels := map[int64]int64{}
	for i := 0; i < 8000; i++ {
		p := int64(r.Intn(200) + 1)
		if levels[p] > 0 && r.Intn(2) == 0 {
			a := int64(r.Intn(int(levels[p])) + 1)
			if !tr.Remove(p, a) {
				t.Fatal("remove")
			}
			levels[p] -= a
			if levels[p] == 0 {
				delete(levels, p)
			}
		} else {
			a := int64(r.Intn(20) + 1)
			tr.Add(p, a)
			levels[p] += a
		}
		_, total, _ := validate(t, tr.root, nil, nil)
		if total.Sign() == 0 {
			continue
		}
		amount := int64(r.Intn(int(total.Int64())) + 1)
		prices := make([]int64, 0, len(levels))
		for p := range levels {
			prices = append(prices, p)
		}
		sort.Slice(prices, func(i, j int) bool { return prices[i] < prices[j] })
		for _, sell := range []bool{false, true} {
			var want int64
			remain := amount
			for i := range prices {
				j := i
				if sell {
					j = len(prices) - 1 - i
				}
				p := prices[j]
				take := min(remain, levels[p])
				want += take * p
				remain -= take
				if remain == 0 {
					break
				}
			}
			got, ok := tr.Quote(amount, sell)
			if !ok || got.Int64() != want {
				t.Fatalf("step=%d amount=%d sell=%v got=%v want=%d", i, amount, sell, got, want)
			}
		}
		if _, ok := tr.Quote(total.Int64()+1, false); ok {
			t.Fatal("insufficient quantity accepted")
		}
	}
}
