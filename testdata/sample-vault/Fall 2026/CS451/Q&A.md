# CS451 Q&A

## 05 - Graphs

Q. Why does parallel BFS need one MapReduce job per hop?
A. A job only sees the frontier it was given; discovering the next ring needs the output of this one. So depth *d* costs *d* jobs.

Q. Why re-emit the adjacency list from the mapper?
A. Reducers only see what mappers emit. Without the structure, the next iteration would have distances but no edges.

Q. What does the damping factor model in PageRank?
A. A random surfer who follows a link with probability {math}`d` and jumps to a random page otherwise, so rank cannot pool in dead ends. See {link}`05 - Graphs#PageRank`.

Q. Is the frontier the same as the visited set?
A. No. Visited = everything with a known distance; frontier = only those found in the last round. {embed width=240}`frontier.png`
