package tests

import (
	"testing"

	pb "github.com/LDouble/campus-academic-api/pkg/academic/ranking/v1"
	"google.golang.org/protobuf/proto"
)

// Dedicated responses and member-projection payloads must not grow accidental
// identity, group size, grade records, or rank fields. HTTP has separate tests.
func TestPrivateRankingCollaborationContractBoundaries(t *testing.T) {
	for _, tc := range []struct {
		msg    proto.Message
		fields []string
	}{
		{&pb.InspectAuthorizedMemberTraceResponse{}, []string{"request_id", "authorization_id", "rule_digest", "view_version", "membership_version", "authorization_version", "base_score", "total_score", "courses", "formula_steps", "publication_version", "class_id"}},
		{&pb.ApplyRankingClassSnapshotResponse{}, []string{"class_id", "membership_version", "projection_proof"}},
		{&pb.RankingClassProjectionMember{}, []string{"student_no", "binding_id", "binding_version", "role", "role_version"}},
		{&pb.GetCustomClassRankingOptionsResponse{}, []string{"confirmation_version"}},
		{&pb.GetCustomClassRankingSummaryResponse{}, []string{"confirmation_version", "buckets"}},
		{&pb.RankingClassScoreBucket{}, []string{"key", "count"}},
		{&pb.ComputeCustomClassRankingResponse{}, []string{"result"}},
		{&pb.RankingCurriculumConflictV2{}, []string{"target_code", "course_keys"}},
	} {
		fd := tc.msg.ProtoReflect().Descriptor().Fields()
		if fd.Len() != len(tc.fields) {
			t.Fatalf("%T fields changed: got=%v want=%v", tc.msg, fd.Len(), len(tc.fields))
		}
		for i, want := range tc.fields {
			if string(fd.Get(i).Name()) != want || int(fd.Get(i).Number()) != i+1 {
				t.Fatalf("%T field %d: got %v want %s", tc.msg, i, fd.Get(i).Name(), want)
			}
		}
	}
}
