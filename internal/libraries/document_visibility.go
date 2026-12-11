package libraries

// Queries using these predicates have documents as d and physical_files as f.
// Membership survives archiving, so it needs an independent active-library check.
const activeVisibleDocumentSQL = `d.deleted_at IS NULL
	AND EXISTS(SELECT 1 FROM libraries live WHERE live.id=d.library_id AND live.disabled_at IS NULL)
	AND ` + visibleDocumentSQL

const memberVisibleDocumentSQL = `EXISTS(SELECT 1 FROM library_role_assignments a JOIN role_permissions p USING(role_id)
	WHERE a.user_id=? AND a.library_id=d.library_id AND p.permission_key='documents.read')
	AND ` + activeVisibleDocumentSQL
