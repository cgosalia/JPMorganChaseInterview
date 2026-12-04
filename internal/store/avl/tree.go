// Package avl implements an augmented AVL tree of price levels. It deliberately
// has no synchronization; its owner must hold a lock across compound operations.
package avl

import "math/big"

// Tree stores one node per distinct price, ordered by ascending numeric price.
// Its zero value is ready to use. Do not copy a non-empty Tree.
type Tree struct{ root *node }

type node struct {
	price           int64
	quantity        big.Int // total at this price
	subtreeQuantity big.Int
	subtreeValue    big.Int
	height          int
	left, right     *node
}

func height(n *node) int {
	if n == nil {
		return 0
	}
	return n.height
}

// refresh recomputes aggregates from immediate children only. Each big.Int owns
// its storage; no mutable big.Int is shared between nodes.
func refresh(n *node) {
	n.height = 1 + max(height(n.left), height(n.right))
	n.subtreeQuantity.Set(&n.quantity)
	n.subtreeValue.Mul(&n.quantity, big.NewInt(n.price))
	if n.left != nil {
		n.subtreeQuantity.Add(&n.subtreeQuantity, &n.left.subtreeQuantity)
		n.subtreeValue.Add(&n.subtreeValue, &n.left.subtreeValue)
	}
	if n.right != nil {
		n.subtreeQuantity.Add(&n.subtreeQuantity, &n.right.subtreeQuantity)
		n.subtreeValue.Add(&n.subtreeValue, &n.right.subtreeValue)
	}
}

func rotateRight(y *node) *node {
	x := y.left
	y.left = x.right
	x.right = y
	refresh(y) // demoted node first
	refresh(x)
	return x
}

func rotateLeft(x *node) *node {
	y := x.right
	x.right = y.left
	y.left = x
	refresh(x)
	refresh(y)
	return y
}

func balance(n *node) *node {
	refresh(n)
	bf := height(n.left) - height(n.right)
	if bf > 1 {
		if height(n.left.left) < height(n.left.right) {
			n.left = rotateLeft(n.left)
		}
		return rotateRight(n)
	}
	if bf < -1 {
		if height(n.right.right) < height(n.right.left) {
			n.right = rotateRight(n.right)
		}
		return rotateLeft(n)
	}
	return n
}

// Add increases an existing level or creates a new level. Inputs must be positive.
func (t *Tree) Add(price, amount int64) {
	if price <= 0 || amount <= 0 {
		panic("avl: non-positive price or amount")
	}
	t.root = insert(t.root, price, amount)
}

func insert(n *node, price, amount int64) *node {
	if n == nil {
		n = &node{price: price}
		n.quantity.SetInt64(amount)
		refresh(n)
		return n
	}
	switch {
	case price < n.price:
		n.left = insert(n.left, price, amount)
	case price > n.price:
		n.right = insert(n.right, price, amount)
	default:
		n.quantity.Add(&n.quantity, big.NewInt(amount))
	}
	return balance(n)
}

// Remove decreases a level by amount and removes the node if it reaches zero.
// False means the requested level/quantity did not exist; nothing was changed.
func (t *Tree) Remove(price, amount int64) bool {
	if price <= 0 || amount <= 0 {
		return false
	}
	var ok bool
	t.root, ok = subtract(t.root, price, amount)
	return ok
}

func subtract(n *node, price, amount int64) (*node, bool) {
	if n == nil {
		return nil, false
	}
	var ok bool
	switch {
	case price < n.price:
		n.left, ok = subtract(n.left, price, amount)
	case price > n.price:
		n.right, ok = subtract(n.right, price, amount)
	default:
		a := big.NewInt(amount)
		if n.quantity.Cmp(a) < 0 {
			return n, false
		}
		n.quantity.Sub(&n.quantity, a)
		if n.quantity.Sign() == 0 {
			return deleteRoot(n), true
		}
		ok = true
	}
	if !ok {
		return n, false
	}
	return balance(n), true
}

// detachMin removes the entire lowest price level, not just one order's amount.
func detachMin(n *node) (rest, smallest *node) {
	if n.left == nil {
		return n.right, n
	}
	n.left, smallest = detachMin(n.left)
	return balance(n), smallest
}

func deleteRoot(n *node) *node {
	if n.left == nil {
		return n.right
	}
	if n.right == nil {
		return n.left
	}
	right, successor := detachMin(n.right)
	successor.left, successor.right = n.left, right
	return balance(successor)
}

func (t *Tree) Empty() bool { return t.root == nil }

// Quote returns the exact cost of amount units and whether enough units exist.
// highestFirst selects SELL priority. It never mutates any node or aggregate.
// At each node it either descends into the preferred subtree, or consumes that
// subtree in O(1) tree-node work and considers the current level and other child.
// At most one child is visited recursively/iteratively at each depth.
func (t *Tree) Quote(amount int64, highestFirst bool) (*big.Int, bool) {
	remaining := big.NewInt(amount)
	if amount <= 0 || t.root == nil || t.root.subtreeQuantity.Cmp(remaining) < 0 {
		return nil, false
	}
	total := new(big.Int)
	var value big.Int
	for n := t.root; n != nil; {
		if remaining.Cmp(&n.subtreeQuantity) == 0 {
			total.Add(total, &n.subtreeValue)
			return total, true
		}
		first, second := n.left, n.right
		if highestFirst {
			first, second = second, first
		}
		if first != nil {
			cmp := remaining.Cmp(&first.subtreeQuantity)
			if cmp < 0 {
				n = first
				continue
			}
			total.Add(total, &first.subtreeValue)
			remaining.Sub(remaining, &first.subtreeQuantity)
			if remaining.Sign() == 0 {
				return total, true
			}
		}
		if remaining.Cmp(&n.quantity) <= 0 {
			value.Mul(remaining, big.NewInt(n.price))
			return total.Add(total, &value), true
		}
		value.Mul(&n.quantity, big.NewInt(n.price))
		total.Add(total, &value)
		remaining.Sub(remaining, &n.quantity)
		n = second
	}
	panic("avl: inconsistent subtree quantities")
}
