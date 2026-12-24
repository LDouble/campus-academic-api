package tests

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/LDouble/campus-academic-api/pkg/academic/ranking/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"
)

type oldRankingService struct {
	pb.UnimplementedAcademicRankingServiceServer
	legacyCalls atomic.Int64
}

func (s *oldRankingService) ComputeRanking(context.Context, *pb.ComputeRankingRequest) (*pb.ComputeRankingResponse, error) {
	s.legacyCalls.Add(1)
	return &pb.ComputeRankingResponse{Outcome: "ranked", TotalScore: "65.00"}, nil
}

// 真实 gRPC 调用旧服务：v2 必须明确未实现，不得把规则送到旧方法。
// 只登记 v1 中真实存在的描述，避免只测到新版服务端桩的默认分支。
func TestRankingV2DoesNotRunOnV1Server(t *testing.T) {
	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	old := &oldRankingService{}
	desc := pb.AcademicRankingService_ServiceDesc
	desc.Methods = nil
	for _, m := range pb.AcademicRankingService_ServiceDesc.Methods {
		switch m.MethodName {
		case "GetRankingOptions", "PrepareRanking", "ListRankingCourses", "ComputeRanking", "GetActualMajor", "ListActualMajorCandidates", "SaveActualMajor", "RebuildProjection":
			desc.Methods = append(desc.Methods, m)
		}
	}
	srv.RegisterService(&desc, old)
	go srv.Serve(lis)
	t.Cleanup(srv.Stop)
	c, err := grpc.NewClient("passthrough:///ranking", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	client := pb.NewAcademicRankingServiceClient(c)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err = client.GetRankingOptionsV2(ctx, &pb.GetRankingOptionsV2Request{}); status.Code(err) != codes.Unimplemented {
		t.Fatalf("旧选项误接受v2: %v", err)
	}
	if _, err = client.ComputeRankingV2(ctx, &pb.ComputeRankingV2Request{RulesV2: &pb.RankingRuleSetV2{SchemaVersion: 2}}); status.Code(err) != codes.Unimplemented {
		t.Fatalf("旧计算误接受v2: %v", err)
	}
	if _, err = client.PreviewRuleMatches(ctx, &pb.PreviewRuleMatchesRequest{}); status.Code(err) != codes.Unimplemented {
		t.Fatalf("旧服务误接受规则预览: %v", err)
	}
	if _, err = client.InspectAuthorizedMemberTrace(ctx, &pb.InspectAuthorizedMemberTraceRequest{}); status.Code(err) != codes.Unimplemented {
		t.Fatalf("旧服务误接受授权核分: %v", err)
	}
	if _, err = client.ApplyRankingClassSnapshot(ctx, &pb.ApplyRankingClassSnapshotRequest{}); status.Code(err) != codes.Unimplemented {
		t.Fatalf("旧服务误接受班级投影: %v", err)
	}
	if _, err = client.GetCustomClassRankingOptions(ctx, &pb.GetCustomClassRankingOptionsRequest{}); status.Code(err) != codes.Unimplemented {
		t.Fatalf("旧服务误接受班级选项: %v", err)
	}
	if _, err = client.ComputeCustomClassRanking(ctx, &pb.ComputeCustomClassRankingRequest{}); status.Code(err) != codes.Unimplemented {
		t.Fatalf("旧服务误接受班级正式计算: %v", err)
	}
	if _, err = client.GetCustomClassRankingSummary(ctx, &pb.GetCustomClassRankingSummaryRequest{}); status.Code(err) != codes.Unimplemented {
		t.Fatalf("旧服务误接受班级匿名汇总: %v", err)
	}
	result, err := client.ComputeRanking(ctx, &pb.ComputeRankingRequest{})
	if err != nil || result.GetTotalScore() != "65.00" || old.legacyCalls.Load() != 1 {
		t.Fatalf("v1独立调用异常: %v %v", result, err)
	}
}

func TestRankingV2PresenceAndOrder(t *testing.T) {
	off := false
	in := &pb.ComputeRankingV2Request{ConfirmedCoursesVersion: "courses-01", ConfigVersion: "policy-02", ConfirmedReferenceVersions: map[string]string{"own": "own-v1", "group": "group-v3", "school": "school-v2"},
		RulesV2: &pb.RankingRuleSetV2{SchemaVersion: 2,
			GroupPolicies: []*pb.CourseGroupPolicy{{GroupId: "general"}, {GroupId: "sport", BonusEligible: &off}},
			ScoreMappings: []*pb.ScoreMappingRule{{RuleId: "first"}, {RuleId: "fallback"}},
		},
	}
	wire, err := proto.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var got pb.ComputeRankingV2Request
	if err = proto.Unmarshal(wire, &got); err != nil || !proto.Equal(in, &got) {
		t.Fatalf("v2序列化异常: %v", err)
	}
	groups := got.GetRulesV2().GetGroupPolicies()
	if groups[0].BonusEligible != nil || groups[1].BonusEligible == nil || *groups[1].BonusEligible {
		t.Fatal("未填的默认可奖励与显式禁止奖励混淆")
	}
}

// 旧版批准的均分政策不等于批准本人最高分：缺省 false，新增能力受独立字段控制。
func TestRankingV2OwnMaxRequiresIndependentWireBit(t *testing.T) {
	old := &pb.RankingReferenceAccessV2{PolicyVersion: "frozen", AllowedScopes: []string{"own_courses"}, AllowReferenceMean: true}
	b, e := proto.Marshal(old)
	if e != nil {
		t.Fatal(e)
	}
	decoded := &pb.RankingReferenceAccessV2{}
	if e = proto.Unmarshal(b, decoded); e != nil || decoded.GetAllowOwnMax() {
		t.Fatal("旧均分许可变为最高分", e)
	}
	single := &pb.RankingReferenceAccessV2{AllowOwnMax: true}
	b, e = proto.Marshal(single)
	if e != nil {
		t.Fatal(e)
	}
	if e = proto.Unmarshal(b, decoded); e != nil || !decoded.AllowOwnMax || decoded.AllowReferenceMean || decoded.AllowDifficultyMean {
		t.Fatal("本人最高分被扩大为其它许可", e)
	}
}

// 预览限定本人课程命中字段，防止将正式成绩、名次或其他成员信息带入预览。
func TestPreviewRuleMatchesContract(t *testing.T) {
	for _, tc := range []struct {
		msg    proto.Message
		fields []string
	}{
		{&pb.PreviewRuleMatchesResponse{}, []string{"matches", "visible_courses_version", "config_version", "curriculum_sha256", "curriculum_merge_context", "curriculum_conflicts"}},
		{&pb.RankingRuleMatch{}, []string{"course_key", "course_name", "group_id", "mapping_rule_ids", "reason", "excluded"}},
		{&pb.RankingCurriculumConflictV2{}, []string{"target_code", "course_keys"}},
	} {
		fields := tc.msg.ProtoReflect().Descriptor().Fields()
		if fields.Len() != len(tc.fields) {
			t.Fatalf("%T 预览字段范围变化", tc.msg)
		}
		for i, want := range tc.fields {
			if string(fields.Get(i).Name()) != want {
				t.Fatalf("%T 预览字段 %d 应为 %s", tc.msg, i, want)
			}
		}
	}
	in := &pb.PreviewRuleMatchesResponse{Matches: []*pb.RankingRuleMatch{{CourseKey: "course", MappingRuleIds: []string{"first", "retake"}}}, VisibleCoursesVersion: "courses", ConfigVersion: "cfg", CurriculumSha256: "synthetic-sha", CurriculumMergeContext: "synthetic-context", CurriculumConflicts: []*pb.RankingCurriculumConflictV2{{TargetCode: "equivalent", CourseKeys: []string{"own-new", "own-old"}}}}
	data, err := proto.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out pb.PreviewRuleMatchesResponse
	if err = proto.Unmarshal(data, &out); err != nil || !proto.Equal(in, &out) {
		t.Fatalf("考试映射与版本未完整保留 %v", err)
	}
}
