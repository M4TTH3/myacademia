---
course: CS451
lecture: 5
---

# 05 - Graphs

Rewritten from the slides in {link}`05 - Graphs.pdf`. Questions are in {link}`Q&A`.

## Representing graphs

{embed}`05 - Graphs.pdf#page=2`

> At web scale the adjacency matrix is hopeless — almost every entry is zero. Store lists.

A graph {math}`G = (V, E)` with {math}`|V| = n` nodes has an {math}`n \times n` adjacency matrix, but at web scale {math}`|E| \ll n^2`. We store **adjacency lists**: one record per node with its out-neighbours.

## Breadth-first search

{embed}`05 - Graphs.pdf#page=3`

> The frontier is what you found last round. Everything else is either done or not reached yet.

{embed width=400}`frontier.png`

Blue nodes are visited, orange ones are the frontier, grey ones are not reached yet.

:::{callout:note} Distance update
A node's distance after round {math}`k` is
```{math}
d_k(v) = \min\Big(d_{k-1}(v),\ \min_{u \to v} d_{k-1}(u) + 1\Big)
```
:::

## Parallel BFS in MapReduce

{embed}`05 - Graphs.pdf#page=4`

```python
def map(node_id, node):
    emit(node_id, node)                  # keep the graph structure
    if node.distance < INF:
        for m in node.adjacency:
            emit(m, node.distance + 1)   # reach the neighbours

def reduce(node_id, values):
    best, node = INF, None
    for v in values:
        if isinstance(v, Node):
            node = v
        else:
            best = min(best, v)
    node.distance = min(node.distance, best)
    emit(node_id, node)
```

:::{callout:warning} One job per hop
Each iteration is a full MapReduce job, and the graph structure is shuffled every time.
:::

## PageRank

{embed}`05 - Graphs.pdf#page=5`

```{math}
PR(v) = \frac{1 - d}{N} + d \sum_{u \to v} \frac{PR(u)}{\operatorname{out}(u)}
```

with damping factor {math}`d = 0.85`.

:::{callout:note fold=closed} Why not just count in-links?
In-link counts are easy to game: a thousand pages nobody links to can all point at yours. PageRank weighs each link by the rank of the page it comes from.
:::

| Algorithm | Jobs per iteration | Stops when                    |
| --------- | -----------------: | ----------------------------- |
| BFS       |                  1 | the frontier is empty         |
| PageRank  |                  2 | ranks change less than {math}`\epsilon` |

See also {link}`Lectures` and the {link}`cheat sheet <Cheat sheet.html>`. The traversal picture is {embed width=300}`bfs-layers.svg`.
