package dream

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vitacore/vitacore/internal/config"
)

func TestDreamPG18ExclusiveEdgePromotion(t *testing.T) {
	db := openDreamDB(t)
	engine := NewEngine(db.pool, config.Config{TenantID: db.tenant})
	entity := db.insert(t, `INSERT INTO kg_entities(tenant_id,scope_domain,canonical_name,entity_type)
		VALUES ($1,'work','Atlas','tool') RETURNING entity_id`)
	const fact = "Atlas uses Go as its primary language."
	turn := db.turn(t, "primary-lang", "interactive", "user_explicit", fact)
	newFrom := db.now.Add(-time.Hour)
	oldEnd := db.now.Add(-30 * time.Minute)
	addEdge := func(fact, trust string, from time.Time, to *time.Time) uuid.UUID {
		return db.insert(t, `INSERT INTO kg_edges
			(tenant_id,scope_domain,src_entity_id,predicate,literal_value,fact_sentence,
			source_session_id,source_turn_ids,source_trust_tier,trust_state,is_exclusive,valid_period,created_at)
			VALUES ($1,'work',$2,'primary_lang',$3,$3,'primary-lang',$4,'user_explicit',$5,true,tstzrange($6,$7,'[)'),$8)
			RETURNING edge_id`, entity, fact, []uuid.UUID{turn}, trust, from, to, db.now)
	}
	early := addEdge("Python", "verified", db.now.Add(-3*time.Hour), &oldEnd)
	late := addEdge("Rust", "corroborated", oldEnd, nil)
	candidate := addEdge(fact, "candidate", newFrom, nil)
	before := db.liveRows(t)
	run, err := engine.RunDry(db.ctx, db.tenant, db.now.Add(-2*time.Hour), db.now)
	if err != nil {
		t.Fatal(err)
	}

	db.exec(t, `UPDATE kg_edges SET conflict_flag=true WHERE tenant_id=$1 AND edge_id=$2`, candidate)
	conflicting := db.liveRows(t)
	if err := engine.ApplyDecision(db.ctx, run, "accept", nil); err == nil || !strings.Contains(err.Error(), "flagged as conflicting") {
		t.Fatalf("conflicting promotion returned %v", err)
	}
	if !reflect.DeepEqual(conflicting, db.liveRows(t)) {
		t.Fatal("blocked promotion changed live rows")
	}
	db.exec(t, `UPDATE kg_edges SET conflict_flag=false WHERE tenant_id=$1 AND edge_id=$2`, candidate)

	run, err = engine.RunDry(db.ctx, db.tenant, db.now.Add(-2*time.Hour), db.now)
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.ApplyDecision(db.ctx, run, "accept", nil); err != nil {
		t.Fatal(err)
	}
	var correct bool
	err = db.pool.QueryRow(db.ctx, `SELECT
		upper(early.valid_period)=$5 AND upper_inf(early.system_period)
		AND upper(late.system_period)=lower(promoted.system_period)
		AND upper_inf(late.valid_period)
		AND early.superseded_by_edge_id=promoted.edge_id AND late.superseded_by_edge_id=promoted.edge_id
		AND promoted.trust_state='verified'
		FROM kg_edges early, kg_edges late, kg_edges promoted
		WHERE early.tenant_id=$1 AND early.edge_id=$2 AND late.edge_id=$3 AND promoted.edge_id=$4`,
		db.tenant, early, late, candidate, newFrom).Scan(&correct)
	if err != nil || !correct {
		t.Fatalf("incorrect exclusive edge intervals or links: %v", err)
	}
	if err := engine.RollbackForTenant(db.ctx, db.tenant, run); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, db.liveRows(t)) {
		t.Fatal("rollback did not restore all edge versions exactly")
	}
}
