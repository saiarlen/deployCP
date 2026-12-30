// Only explicit regular expressions run here. The viewer terminates a slow
// search, leaving the page responsive and the original log data untouched.
self.onmessage = ({data: {query, lines}}) => {
  try {
    const pattern = new RegExp(query, 'gi');
    const results = [];
    lines.forEach((line, index) => {
      const ranges = [];
      for (const hit of line.matchAll(pattern)) ranges.push(hit.index, hit[0].length);
      if (ranges.length) results.push({index, ranges});
    });
    self.postMessage(results);
  } catch {
    self.postMessage(null);
  }
};
