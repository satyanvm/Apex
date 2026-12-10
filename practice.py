def topo_order(graph: list[dict[str, Any]]) -> list[str, dict[str, Any]]:

	by_key: dict[str, dict[str, Any]] = {}
	for n in graph:
		key = n.get("key")
		if not key:
			raise GraphError("node without a key")
		if key in by_key:
			raise GraphError("node already exists, duplicate key found")
		by_key[key] = n
	
	indeg: dict[str, int] = {k: 0 for k in by_key}
	dependents: list[str, list[str]] = {k: [] for k in by_key}

	for key, n in by_key.items():
		for dep in n.get("dependsOn") or []:
			if dep not in by_key:
				raise GraphError("Unknown dependency found")
			indeg[key] += 1
			dependents[dep].append(key)
	
	

