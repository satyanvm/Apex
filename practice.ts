// Activepieces is in TypeScript while other parts of DAGly is not. So, gen-index.ts is the way by which 
// other parts of the repo which are in Golang and Python can read the pieces.

// the type for a node
interface IndexNode {
	id: string;              // "pieces.<slug>.<name>", e.g. pieces.slack.send_message
	piece: string;           // npm package name
	pieceVersion: string;
	pieceDisplayName: string;
	categories: string[];    // used by build-web.mjs for clustering
	action: string;          // action OR trigger name (one field for both)
	label: string;
	description: string;
	kind: 'action' | 'trigger';
	strategy?: 'webhook' | 'polling' | 'app_webhook';  // triggers only
	search: string[];        // keywords
	auth: IndexAuth;
	props: IndexProp[];
  }


// we store the keys in AP_NAME_AUTH format
function credentialKeyFor(slug: string): string {
	return `AP_${slug.toUpperCase().replace(/-/g, '_')}_AUTH`;
  }


// A piece can have different auth types (oauth2, secret_text, basic_auth, custom_auth)
function authBlock(piece: LoadedPiece) : IndexAuth{
	const t = String(piece.auth?.type ?? '').toLowerCase();
	if(!t) return { type: 'none', credentialKey: null, required: false };
	const auth: IndexAuth = {
		type: t, 
		credentialKey: credentialKeyFor(piece.slug),
		required: piece.auth?.required != false,
	};

	if(piece.auth?.displayName) auth.displayName = String(piece.auth.displayName);
	if((piece.auth as any)?.description) auth.description = String((piece.auth as any).description);
	if(t === 'custom_auth'){

	}


}







function findScopeDir(baseDir: string): string | null {
	let dir = baseDir;

	for(int i = 0; i < 8; i++){
		const cand = path.join(dir, 'node_modules', '@activepieces');
		if(fs.existsSync(cand) && fs.statSync(cand).isDirectory()) return cand;
		const parent = path.dirname(dir);
		if(parent == dir) break;
		dir = parent;
	}

	return null;
}






























async def seed_agents(run_id: str, plan: Graphplan) -> dict[str, str]:

	






















