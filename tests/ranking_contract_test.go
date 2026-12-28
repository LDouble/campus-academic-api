package tests

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	pb "github.com/LDouble/campus-academic-api/pkg/academic/ranking/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestRankingSubjectConfirmationScopeIsAnIndependentOptionalField(t *testing.T) {
	current := &pb.RankingSubject{
		Provider: "university", EducationLevel: "undergraduate", StudentNo: "example",
		RequesterScope: "account", ConfirmationScope: "binding-generation",
	}
	file := protodesc.ToFileDescriptorProto(current.ProtoReflect().Descriptor().ParentFile())
	for _, message := range file.MessageType {
		if message.GetName() == "RankingSubject" {
			message.Field = message.Field[:4]
		}
	}
	legacyFile, err := protodesc.NewFile(file, protoregistry.GlobalFiles)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := proto.Marshal(current)
	if err != nil {
		t.Fatal(err)
	}
	legacy := dynamicpb.NewMessage(legacyFile.Messages().ByName("RankingSubject"))
	if err := proto.Unmarshal(wire, legacy); err != nil {
		t.Fatal(err)
	}
	for i, expected := range []string{"university", "undergraduate", "example", "account"} {
		field := legacy.Descriptor().Fields().ByNumber(protoreflect.FieldNumber(i + 1))
		if field == nil || legacy.Get(field).String() != expected {
			t.Fatalf("旧调用方的字段 %d 被改变", i+1)
		}
	}
	for _, relay := range []bool{true, false} {
		if !relay {
			legacy.SetUnknown(nil)
		}
		relayed, err := proto.Marshal(legacy)
		if err != nil {
			t.Fatal(err)
		}
		var restored pb.RankingSubject
		if err := proto.Unmarshal(relayed, &restored); err != nil {
			t.Fatal(err)
		}
		expected := proto.Clone(current).(*pb.RankingSubject)
		if !relay {
			expected.ConfirmationScope = ""
		}
		if !proto.Equal(&restored, expected) {
			t.Fatalf("排名主体在跨版本转发时变化，保留未知字段=%t", relay)
		}
	}
}

func TestActualMajorCategoryPolicySurvivesOldClientRelay(t *testing.T) {
	policy := &pb.ActualMajorValidation{
		MinMajorCourses:       1,
		MajorCourseTypes:      []string{"专业知识必修课程"},
		MajorCourseCategories: []string{"专业类课程"},
	}
	wire, err := proto.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	// 旧客户端只认识前五个字段；新增大类配置应作为未知字段保留。
	file := protodesc.ToFileDescriptorProto(policy.ProtoReflect().Descriptor().ParentFile())
	for _, message := range file.MessageType {
		if message.GetName() == "ActualMajorValidation" {
			message.Field = message.Field[:5]
		}
	}
	legacyFile, err := protodesc.NewFile(file, protoregistry.GlobalFiles)
	if err != nil {
		t.Fatal(err)
	}
	legacy := dynamicpb.NewMessage(legacyFile.Messages().ByName("ActualMajorValidation"))
	if err = proto.Unmarshal(wire, legacy); err != nil {
		t.Fatal(err)
	}
	legacyTypes := legacy.Get(legacy.Descriptor().Fields().ByNumber(5)).List()
	if legacyTypes.Len() != 1 || legacyTypes.Get(0).String() != "专业知识必修课程" {
		t.Fatal("旧类型配置的字段编号或含义发生变化")
	}
	relayed, err := proto.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	var restored pb.ActualMajorValidation
	if err = proto.Unmarshal(relayed, &restored); err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(policy, &restored) {
		t.Fatalf("经过旧客户端后配置丢失: got=%v want=%v", &restored, policy)
	}
}

func TestRankingOptionsExtensionsSurviveOldClientRelay(t *testing.T) {
	for _, tc := range []struct {
		name       string
		message    proto.Message
		legacySize int
	}{
		{
			name: "candidate-view",
			message: &pb.ListActualMajorCandidatesResponse{
				Candidates:        []*pb.ActualMajorCandidate{{GroupKey: "class", Eligible: true}},
				CandidatesVersion: strings.Repeat("a", 64),
			},
			legacySize: 1,
		},
		{
			name: "confirmed-choice",
			message: &pb.SaveActualMajorRequest{
				TargetGroupKey:             "class",
				ExpectedRevision:           proto.Uint64(0),
				ConfirmedCandidatesVersion: strings.Repeat("a", 64),
			},
			legacySize: 4,
		},
		{
			name: "request",
			message: &pb.GetRankingOptionsRequest{
				Period:         &pb.PeriodSelection{Mode: "terms"},
				AutoLatest:     true,
				IncludeCourses: true,
			},
			legacySize: 4,
		},
		{
			name: "response",
			message: &pb.GetRankingOptionsResponse{
				VisibleCoursesVersion: "unchanged-course-scope",
				ResolvedPeriod:        &pb.PeriodSelection{Mode: "terms", TermCodes: []string{"2026-2027-1"}},
				VisibleCourses: []*pb.RankingCourse{{
					CourseKey: "course-1", CourseCode: "001", CourseName: "高等数学", CourseType: "必修", OwnHasGrades: true,
				}},
			},
			legacySize: 9,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wire, err := proto.Marshal(tc.message)
			if err != nil {
				t.Fatal(err)
			}
			descriptor := tc.message.ProtoReflect().Descriptor()
			file := protodesc.ToFileDescriptorProto(descriptor.ParentFile())
			for _, message := range file.MessageType {
				if message.GetName() == string(descriptor.Name()) {
					// 旧客户端仍可读取原有字段，并在转发时保留新增字段。
					message.Field = message.Field[:tc.legacySize]
				}
			}
			legacyFile, err := protodesc.NewFile(file, protoregistry.GlobalFiles)
			if err != nil {
				t.Fatal(err)
			}
			legacy := dynamicpb.NewMessage(legacyFile.Messages().ByName(descriptor.Name()))
			if err = proto.Unmarshal(wire, legacy); err != nil {
				t.Fatal(err)
			}
			relayed, err := proto.Marshal(legacy)
			if err != nil {
				t.Fatal(err)
			}
			restored := tc.message.ProtoReflect().New().Interface()
			if err = proto.Unmarshal(relayed, restored); err != nil {
				t.Fatal(err)
			}
			if !proto.Equal(tc.message, restored) {
				t.Fatalf("经过旧客户端后选项字段丢失: got=%v want=%v", restored, tc.message)
			}
		})
	}
}

func rankingStringPtr(v string) *string { return &v }

func rankingUint32Ptr(v uint32) *uint32 { return &v }

func rankingBoolPtr(v bool) *bool { return &v }

// sampleRankingRuleSetV2 构造覆盖嵌套 fallback、optional 字段、难度修正与加分项的完整规则集。
func sampleRankingRuleSetV2() *pb.RankingRuleSetV2 {
	return &pb.RankingRuleSetV2{
		SchemaVersion: 2,
		Period: &pb.PeriodSelection{
			Mode:      "terms",
			TermCodes: []string{"2026-2027-1"},
		},
		GroupRules: []*pb.CourseGroupRule{{
			GroupId: "major-required",
			Name:    "专业必修",
			Matcher: &pb.CourseMatcher{
				MatchAny: []*pb.MatchCondition{{
					Field:  "raw_type",
					Op:     "exact",
					Values: []string{"专业必修"},
				}},
				ExcludeAny: []*pb.MatchCondition{{
					Field:  "course_name",
					Op:     "contains",
					Values: []string{"实验"},
				}},
			},
		}},
		GroupPolicies: []*pb.CourseGroupPolicy{{
			GroupId:           "major-required",
			Enabled:           true,
			Selection:         "highest",
			CreditLimit:       rankingStringPtr("12.0"),
			Boundary:          "partial",
			MaxCourses:        rankingUint32Ptr(6),
			MinCourses:        rankingUint32Ptr(2),
			Weight:            "1.5",
			ContributionLimit: rankingStringPtr("20"),
			DifficultyExempt:  false,
			BonusEligible:     rankingBoolPtr(false),
		}},
		CourseOverrides: []*pb.CourseGroupOverride{{
			CourseKey: "course-override-1",
			GroupId:   "major-required",
		}},
		ExcludedCourseKeys: []string{"course-excluded-1"},
		ExcludedMatchers: []*pb.CourseMatcher{{
			MatchAny: []*pb.MatchCondition{{
				Field:  "course_code",
				Op:     "prefix",
				Values: []string{"PE"},
			}},
		}},
		Attempts: &pb.AttemptRulesV2{
			Preset:          "retake_pass_line",
			Makeup:          "pass_line",
			Retake:          "pass_line",
			Improvement:     "highest",
			MultipleMakeups: "latest",
			PassLineScore:   rankingStringPtr("60"),
		},
		ScoreMappings: []*pb.ScoreMappingRule{{
			RuleId:     "pass-text",
			Label:      "合格文本映射",
			RawTextIn:  []string{"合格", "通过"},
			NumericMin: rankingStringPtr("60"),
			NumericMax: rankingStringPtr("100"),
			CourseMatcher: &pb.CourseMatcher{
				MatchAny: []*pb.MatchCondition{{
					Field:  "term_code",
					Op:     "exact",
					Values: []string{"2026-2027-1"},
				}},
			},
			CourseGroupIn: []string{"major-required"},
			Resolve: &pb.ScoreValueResolver{
				Kind: "reference",
				Reference: &pb.ReferenceSpec{
					Scope: "group_course_term",
					Stat:  "avg",
					Fallback: &pb.ScoreValueResolver{
						Kind: "reference",
						Reference: &pb.ReferenceSpec{
							Scope: "group_course",
							Stat:  "max",
							Fallback: &pb.ScoreValueResolver{
								Kind: "reference",
								Reference: &pb.ReferenceSpec{
									Scope: "school_course_term",
									Stat:  "avg",
									Fallback: &pb.ScoreValueResolver{
										Kind: "reference",
										Reference: &pb.ReferenceSpec{
											Scope: "school_course",
											Stat:  "avg",
											Fallback: &pb.ScoreValueResolver{
												Kind:     "clamp",
												ClampMin: rankingStringPtr("0"),
												ClampMax: rankingStringPtr("100"),
											},
										},
									},
								},
							},
						},
					},
				},
			},
		}},
		BaseAggregator:        "group_weighted",
		WithinGroupAggregator: "credit_weighted",
		Difficulty: &pb.DifficultyModifierConfig{
			Enabled:   true,
			Base:      "100",
			MinFactor: rankingStringPtr("0.8"),
			MaxFactor: rankingStringPtr("1.2"),
			AverageSource: &pb.ReferenceSpec{
				Scope: "own_courses",
				Stat:  "avg",
				Fallback: &pb.ScoreValueResolver{
					Kind:       "fixed",
					FixedValue: rankingStringPtr("75"),
				},
			},
		},
		BonusTerms: []*pb.BonusTerm{{
			TermId: "credit-bonus",
			Label:  "学分加分",
			Kind:   "counted_credit_bonus",
			Rate:   "0.1",
			Cap:    rankingStringPtr("3"),
		}},
	}
}

// TestRankingRuleSetV2RoundTrip 验证完整 v2 规则集经 protobuf 与 protojson 往返后保持一致。
func TestRankingRuleSetV2RoundTrip(t *testing.T) {
	original := sampleRankingRuleSetV2()

	wire, err := proto.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	var fromWire pb.RankingRuleSetV2
	if err = proto.Unmarshal(wire, &fromWire); err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(original, &fromWire) {
		t.Fatalf("protobuf 往返后规则集不一致: got=%v want=%v", &fromWire, original)
	}

	jsonWire, err := protojson.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	var fromJSON pb.RankingRuleSetV2
	if err = protojson.Unmarshal(jsonWire, &fromJSON); err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(original, &fromJSON) {
		t.Fatalf("protojson 往返后规则集不一致: got=%v want=%v", &fromJSON, original)
	}

	policy := fromJSON.GetGroupPolicies()[0]
	if policy.CreditLimit == nil || policy.GetCreditLimit() != "12.0" {
		t.Fatal("optional credit_limit 在往返后丢失")
	}
	if policy.MaxCourses == nil || policy.GetMaxCourses() != 6 {
		t.Fatal("optional max_courses 在往返后丢失")
	}
	if policy.MinCourses == nil || policy.GetMinCourses() != 2 {
		t.Fatal("optional min_courses 在往返后丢失")
	}
	if policy.ContributionLimit == nil || policy.GetContributionLimit() != "20" {
		t.Fatal("optional contribution_limit 在往返后丢失")
	}
	if policy.BonusEligible == nil || policy.GetBonusEligible() {
		t.Fatal("optional bonus_eligible=false 在往返后丢失")
	}
	if fromJSON.GetAttempts().PassLineScore == nil || fromJSON.GetAttempts().GetPassLineScore() != "60" {
		t.Fatal("optional pass_line_score 在往返后丢失")
	}

	fallback := fromJSON.GetScoreMappings()[0].GetResolve().GetReference().GetFallback()
	depth := 0
	for fallback != nil {
		depth++
		if fallback.GetReference() == nil {
			break
		}
		fallback = fallback.GetReference().GetFallback()
	}
	if depth != 4 {
		t.Fatalf("嵌套 ReferenceSpec fallback 层数变化: got=%d want=4", depth)
	}
	if fromJSON.GetDifficulty().GetAverageSource().GetFallback().GetFixedValue() != "75" {
		t.Fatal("DifficultyModifierConfig.average_source 往返后丢失")
	}
	if fromJSON.GetBonusTerms()[0].Cap == nil || fromJSON.GetBonusTerms()[0].GetCap() != "3" {
		t.Fatal("BonusTerm.cap 往返后丢失")
	}
}

func messageFieldNames(desc protoreflect.MessageDescriptor) map[string]protoreflect.FieldNumber {
	fields := desc.Fields()
	names := make(map[string]protoreflect.FieldNumber, fields.Len())
	for i := 0; i < fields.Len(); i++ {
		field := fields.Get(i)
		names[string(field.Name())] = field.Number()
	}
	return names
}

func assertExactFields(t *testing.T, message proto.Message, want map[string]protoreflect.FieldNumber) {
	t.Helper()
	got := messageFieldNames(message.ProtoReflect().Descriptor())
	if len(got) != len(want) {
		t.Fatalf("%s 字段数量变化: got=%v want=%v", message.ProtoReflect().Descriptor().Name(), got, want)
	}
	for name, number := range want {
		gotNumber, ok := got[name]
		if !ok {
			t.Fatalf("%s 缺少字段 %s", message.ProtoReflect().Descriptor().Name(), name)
		}
		if gotNumber != number {
			t.Fatalf("%s 字段 %s 编号变化: got=%d want=%d", message.ProtoReflect().Descriptor().Name(), name, gotNumber, number)
		}
	}
}

// TestRankingV2ResponseFieldCompleteness 验证预览与正式计算响应字段完备，且预览不含群体排名结果。
func TestRankingV2ResponseFieldCompleteness(t *testing.T) {
	preview := &pb.PreviewRuleMatchesResponse{
		Valid:             true,
		Diagnostics:       []*pb.RuleDiagnostic{{Severity: "warning", Code: "unused_group", Field: "group_rules", Message: "分组未命中课程"}},
		Matches:           []*pb.PreviewCourseMatch{{CourseKey: "course-1", CourseCode: "001", CourseName: "高等数学", TermCode: "2026-2027-1", OriginalType: "必修", MatchedGroupId: "major-required", MatchedGroupName: "专业必修", GroupBasis: "matcher", MappingRuleId: "pass-text"}},
		CanonicalRuleHash: "rule-hash",
		Versions:          &pb.RankingVersionsV2{BundleVersion: "bundle-1", CanonicalRuleHash: "rule-hash", SchoolStatisticsBatchId: "batch-1"},
		OwnBaseScore:      "86.5",
		OwnTotalScore:     "87.0",
		OwnBonuses:        []*pb.BonusExplanation{{TermId: "credit-bonus", Label: "学分加分", Kind: "counted_credit_bonus", EligibleCredit: "5", Rate: "0.1", Cap: "3", Amount: "0.5", RoundingDelta: "0"}},
		OwnFormulaSteps:   []*pb.FormulaStep{{Stage: "aggregate", FormulaId: "base", Label: "基础分", Operands: []*pb.FormulaOperand{{Name: "credit", Value: "5", Label: "学分"}}, Result: "86.5", RoundingDelta: "0", ReasonCode: "ok"}},
		OwnCourses:        []*pb.CourseExplanationV2{{CourseKey: "course-1", Included: true, BonusEligible: true}},
	}
	assertExactFields(t, preview, map[string]protoreflect.FieldNumber{
		"valid":               1,
		"diagnostics":         2,
		"matches":             3,
		"canonical_rule_hash": 4,
		"versions":            5,
		"own_base_score":      6,
		"own_total_score":     7,
		"own_bonuses":         8,
		"own_formula_steps":   9,
		"own_courses":         10,
	})
	previewFields := preview.ProtoReflect().Descriptor().Fields()
	for _, leaked := range []string{"rank", "participants", "population", "groups", "outcome", "exclusions"} {
		if previewFields.ByName(protoreflect.Name(leaked)) != nil {
			t.Fatalf("PreviewRuleMatchesResponse 不得包含群体字段 %s", leaked)
		}
	}

	compute := &pb.ComputeRankingV2Response{
		Outcome:      "ranked",
		Rank:         3,
		Participants: 40,
		BaseScore:    "86.5",
		TotalScore:   "87.0",
		Bonuses:      preview.OwnBonuses,
		Groups:       []*pb.GroupScoreSummary{{GroupId: "major-required", GroupName: "专业必修", AverageScore: "86.5", CountedCredit: "5", IncludedCourses: 2, Weight: "1.5", Contribution: "86.5", RoundingDelta: "0"}},
		FormulaSteps: preview.OwnFormulaSteps,
		Exclusions:   []*pb.ExclusionCount{{Reason: "excluded_by_rule", Count: 1}},
		Courses:      preview.OwnCourses,
		Versions:     preview.Versions,
		DataCutoff:   timestamppb.Now(),
		ViewVersion:  "view-1",
		Population:   &pb.PopulationSummary{Kind: "enrollment", Label: "计科 2301", GroupKey: "class-1", Candidates: 40},
		Reason:       "",
	}
	assertExactFields(t, compute, map[string]protoreflect.FieldNumber{
		"outcome":       1,
		"rank":          2,
		"participants":  3,
		"base_score":    4,
		"total_score":   5,
		"bonuses":       6,
		"groups":        7,
		"formula_steps": 8,
		"exclusions":    9,
		"courses":       10,
		"versions":      11,
		"data_cutoff":   12,
		"view_version":  13,
		"population":    14,
		"reason":        15,
	})

	wire, err := proto.Marshal(compute)
	if err != nil {
		t.Fatal(err)
	}
	var restored pb.ComputeRankingV2Response
	if err = proto.Unmarshal(wire, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.GetRank() != 3 || restored.GetParticipants() != 40 || restored.GetTotalScore() != "87.0" {
		t.Fatalf("ComputeRankingV2Response 关键字段往返丢失: %+v", &restored)
	}
}

// TestAcademicRankingServiceRPCInventory 约束原有方法和新增候选确认入口的顺序及消息类型。
func TestAcademicRankingServiceRPCInventory(t *testing.T) {
	service := pb.File_academic_ranking_v1_ranking_proto.Services().ByName("AcademicRankingService")
	if service == nil {
		t.Fatal("缺少 AcademicRankingService")
	}
	want := []struct {
		name   protoreflect.Name
		input  protoreflect.Name
		output protoreflect.Name
	}{
		{"GetRankingOptions", "GetRankingOptionsRequest", "GetRankingOptionsResponse"},
		{"ListRankingCourses", "ListRankingCoursesRequest", "ListRankingCoursesResponse"},
		{"PrepareRanking", "PrepareRankingRequest", "PrepareRankingResponse"},
		{"ComputeRanking", "ComputeRankingRequest", "ComputeRankingResponse"},
		{"GetActualMajor", "GetActualMajorRequest", "GetActualMajorResponse"},
		{"ListActualMajorCandidates", "ListActualMajorCandidatesRequest", "ListActualMajorCandidatesResponse"},
		{"SaveActualMajor", "SaveActualMajorRequest", "SaveActualMajorResponse"},
		{"RebuildProjection", "RebuildProjectionRequest", "RebuildProjectionResponse"},
		{"GetRankingOptionsV2", "GetRankingOptionsV2Request", "GetRankingOptionsV2Response"},
		{"PreviewRuleMatches", "PreviewRuleMatchesRequest", "PreviewRuleMatchesResponse"},
		{"ComputeRankingV2", "ComputeRankingV2Request", "ComputeRankingV2Response"},
		{"ConfirmActualMajor", "ConfirmActualMajorRequest", "ConfirmActualMajorResponse"},
	}
	methods := service.Methods()
	if methods.Len() != len(want) {
		t.Fatalf("AcademicRankingService 方法数量变化: got=%d want=%d", methods.Len(), len(want))
	}
	for i, item := range want {
		method := methods.Get(i)
		if method.Name() != item.name {
			t.Fatalf("第 %d 个 RPC 名称变化: got=%s want=%s", i, method.Name(), item.name)
		}
		if method.Input().Name() != item.input || method.Output().Name() != item.output {
			t.Fatalf("RPC %s 请求或响应类型变化: got=%s/%s want=%s/%s", item.name, method.Input().Name(), method.Output().Name(), item.input, item.output)
		}
	}

	// 旧客户端仍按原字段编号读取 v1 规则与计算结果。
	v1RuleFields := messageFieldNames((&pb.RankingRuleSet{}).ProtoReflect().Descriptor())
	if v1RuleFields["schema_version"] != 1 || v1RuleFields["type_merges"] != 12 || len(v1RuleFields) != 12 {
		t.Fatalf("RankingRuleSet v1 字段被改动: %v", v1RuleFields)
	}
	v1ComputeFields := messageFieldNames((&pb.ComputeRankingResponse{}).ProtoReflect().Descriptor())
	if v1ComputeFields["outcome"] != 1 || v1ComputeFields["reason"] != 12 || len(v1ComputeFields) != 12 {
		t.Fatalf("ComputeRankingResponse v1 字段被改动: %v", v1ComputeFields)
	}

	forbidden := []protoreflect.Name{
		"reviewed_rule_hashes",
		"canonical_json",
		"merge_receipts_json",
		"class_projection_proof",
		"policy_digest",
		"confirmed_reference_versions",
	}
	messages := pb.File_academic_ranking_v1_ranking_proto.Messages()
	for i := 0; i < messages.Len(); i++ {
		fields := messages.Get(i).Fields()
		for _, name := range forbidden {
			if fields.ByName(name) != nil {
				t.Fatalf("公开契约泄露内部字段 %s.%s", messages.Get(i).Name(), name)
			}
		}
	}
}

// protoRoundTrip 将消息经 protobuf 编解码后返回副本。
func protoRoundTrip[T proto.Message](t *testing.T, original T) T {
	t.Helper()
	wire, err := proto.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	restored := original.ProtoReflect().New().Interface().(T)
	if err = proto.Unmarshal(wire, restored); err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(original, restored) {
		t.Fatalf("protobuf 往返后消息不一致: got=%v want=%v", restored, original)
	}
	return restored
}

// truncateMessageFields 构造仅保留不超过 maxNumber 字段的旧版消息描述符。
func truncateMessageFields(t *testing.T, message proto.Message, maxNumber protoreflect.FieldNumber) protoreflect.MessageDescriptor {
	t.Helper()
	descriptor := message.ProtoReflect().Descriptor()
	file := protodesc.ToFileDescriptorProto(descriptor.ParentFile())
	for _, item := range file.MessageType {
		if item.GetName() != string(descriptor.Name()) {
			continue
		}
		kept := item.Field[:0]
		for _, field := range item.Field {
			if field.GetNumber() <= int32(maxNumber) {
				kept = append(kept, field)
			}
		}
		item.Field = kept
	}
	legacyFile, err := protodesc.NewFile(file, protoregistry.GlobalFiles)
	if err != nil {
		t.Fatal(err)
	}
	legacy := legacyFile.Messages().ByName(descriptor.Name())
	if legacy == nil {
		t.Fatalf("截断后缺少消息 %s", descriptor.Name())
	}
	return legacy
}

// TestCourseExplanationV2ReferenceUsageRoundTrip 验证成绩映射与难度修正参考分依据可同时往返，且兼容汇总字段保留。
func TestCourseExplanationV2ReferenceUsageRoundTrip(t *testing.T) {
	original := &pb.CourseExplanationV2{
		CourseKey:          "course-1",
		CourseCode:         "001",
		CourseName:         "高等数学",
		TermCode:           "2026-2027-1",
		OriginalScore:      "合格",
		AdoptedScore:       "86.5",
		OriginalCredit:     "4",
		CountedCredit:      "4",
		OriginalType:       "必修",
		MatchedGroupId:     "major-required",
		MatchedGroupName:   "专业必修",
		GroupBasis:         "matcher",
		MappingRuleId:      "pass-text",
		ReferenceScopeUsed: "group_course",
		DifficultyFactor:   "1.05",
		Included:           true,
		BonusEligible:      true,
		Contribution:       "86.5",
		MappingReference: &pb.ReferenceUsage{
			ScopeUsed: "group_course",
			Stat:      "avg",
		},
		DifficultyReference: &pb.ReferenceUsage{
			ScopeUsed:      "school_course",
			Stat:           "avg",
			FallbackUsed:   true,
			FallbackReason: "insufficient_participants",
		},
	}
	assertExactFields(t, original, map[string]protoreflect.FieldNumber{
		"course_key":           1,
		"course_code":          2,
		"course_name":          3,
		"term_code":            4,
		"original_score":       5,
		"adopted_score":        6,
		"original_credit":      7,
		"counted_credit":       8,
		"original_type":        9,
		"original_category":    10,
		"matched_group_id":     11,
		"matched_group_name":   12,
		"group_basis":          13,
		"mapping_rule_id":      14,
		"reference_scope_used": 15,
		"difficulty_factor":    16,
		"difficulty_exempt":    17,
		"bonus_eligible":       18,
		"included":             19,
		"reason":               20,
		"contribution":         21,
		"attempt_evidence":     22,
		"mapping_reference":    23,
		"difficulty_reference": 24,
		"aggregation_group_id": 25,
		"study_term_code":      26,
		"eligibility_credit":   27,
	})
	assertExactFields(t, original.GetMappingReference(), map[string]protoreflect.FieldNumber{
		"scope_used":      1,
		"stat":            2,
		"fallback_used":   3,
		"fallback_reason": 4,
	})

	restored := protoRoundTrip(t, original)
	if restored.GetReferenceScopeUsed() != "group_course" {
		t.Fatalf("兼容汇总字段 reference_scope_used 往返丢失: got=%q", restored.GetReferenceScopeUsed())
	}
	if restored.GetMappingReference().GetScopeUsed() != "group_course" || restored.GetMappingReference().GetStat() != "avg" {
		t.Fatalf("mapping_reference 往返丢失: %+v", restored.GetMappingReference())
	}
	if restored.GetMappingReference().GetFallbackUsed() || restored.GetMappingReference().GetFallbackReason() != "" {
		t.Fatalf("mapping_reference 不应携带未使用的回退信息: %+v", restored.GetMappingReference())
	}
	difficulty := restored.GetDifficultyReference()
	if difficulty.GetScopeUsed() != "school_course" || difficulty.GetStat() != "avg" || !difficulty.GetFallbackUsed() || difficulty.GetFallbackReason() != "insufficient_participants" {
		t.Fatalf("difficulty_reference 往返丢失: %+v", difficulty)
	}

	jsonWire, err := protojson.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	var fromJSON pb.CourseExplanationV2
	if err = protojson.Unmarshal(jsonWire, &fromJSON); err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(original, &fromJSON) {
		t.Fatalf("protojson 往返后课程解释不一致: got=%v want=%v", &fromJSON, original)
	}
}

// TestRankingV2PopulationAndOwnYears 约束选择失效与本人学年证据的独立性，旧调用方仍按原字段读取。
func TestRankingV2PopulationAndOwnYears(t *testing.T) {
	population := &pb.PopulationSummary{Kind: "actual_major", Label: "当前班级", GroupKey: "current", Candidates: 1}
	assertExactFields(t, population, map[string]protoreflect.FieldNumber{
		"kind": 1, "label": 2, "group_key": 3, "candidates": 4, "selection_status": 5,
	})
	for _, choice := range []string{"", "applied", "not_selected", "source_changed", "target_unavailable", "ineligible"} {
		population.SelectionStatus = choice
		got := protoRoundTrip(t, &pb.GetRankingOptionsV2Response{
			Population:             population,
			AvailableAcademicYears: []string{"2024-2025", "2025-2026"},
			OwnAcademicYears:       []string{"2025-2026"},
			Terms:                  []*pb.TermOption{{AcademicYear: "2025-2026", TermCode: "2025-2026-1"}},
		})
		if !proto.Equal(got.GetPopulation(), population) || len(got.GetOwnAcademicYears()) != 1 ||
			got.GetOwnAcademicYears()[0] != "2025-2026" || len(got.GetTerms()) != 1 || got.GetTerms()[0].GetOwnHasGrades() {
			t.Fatalf("本人学年证据不能改变具体学期或比较范围 %+v", got)
		}
	}
}

// TestReferenceSnapshotVersionRoundTripAndCompatibility 验证参照快照版本字段往返读写，以及新旧二进制互操作。
func TestReferenceSnapshotVersionRoundTripAndCompatibility(t *testing.T) {
	versions := &pb.RankingVersionsV2{
		ConfirmationContextVersion: strings.Repeat("a", 64),
		Base:                       &pb.RankingVersions{SchemaVersion: 2, MappingVersion: "map-1", ConfigVersion: "cfg-1"},
		BundleVersion:              "bundle-1",
		CanonicalRuleHash:          "rule-hash",
		SchoolStatisticsBatchId:    "batch-1",
		ReferenceSnapshotVersion:   "ref-snap-1",
	}
	options := &pb.GetRankingOptionsV2Response{
		VisibilityNotice:         "仅本人可见",
		AvailableAcademicYears:   []string{"2025-2026"},
		VisibleCoursesVersion:    "courses-1",
		SchoolStatisticsBatchId:  "batch-1",
		ReferenceSnapshotVersion: "ref-snap-1",
		Versions:                 versions,
	}
	compute := &pb.ComputeRankingV2Request{
		ConfirmedCoursesVersion:           "courses-1",
		ExpectedBundleVersion:             "bundle-1",
		OperationId:                       "op-1",
		ConfirmedReferenceSnapshotVersion: "ref-snap-1",
	}

	assertExactFields(t, versions, map[string]protoreflect.FieldNumber{
		"base":                         1,
		"bundle_version":               2,
		"canonical_rule_hash":          3,
		"school_statistics_batch_id":   4,
		"reference_snapshot_version":   5,
		"operator_revision":            6,
		"confirmation_context_version": 7,
	})
	assertExactFields(t, options, map[string]protoreflect.FieldNumber{
		"population":                  1,
		"profile":                     2,
		"terms":                       3,
		"course_types":                4,
		"defaults":                    5,
		"versions":                    6,
		"visibility_notice":           7,
		"available_attempt_presets":   8,
		"visible_courses_version":     9,
		"resolved_period":             10,
		"visible_courses":             11,
		"allowed_reference_scopes":    12,
		"difficulty_available":        13,
		"school_statistics_batch_id":  14,
		"reference_snapshot_version":  15,
		"available_course_preset_ids": 16,
		"available_academic_years":    17,
		"own_academic_years":          18,
	})
	assertExactFields(t, compute, map[string]protoreflect.FieldNumber{
		"subject":                              1,
		"policy":                               2,
		"scope":                                3,
		"rules":                                4,
		"confirmed_courses_version":            5,
		"expected_bundle_version":              6,
		"operation_id":                         7,
		"confirmed_reference_snapshot_version": 8,
	})

	if protoRoundTrip(t, versions).GetReferenceSnapshotVersion() != "ref-snap-1" {
		t.Fatal("RankingVersionsV2.reference_snapshot_version 往返丢失")
	}
	if protoRoundTrip(t, versions).GetConfirmationContextVersion() != strings.Repeat("a", 64) {
		t.Fatal("试算的比较人群确认摘要往返丢失")
	}
	if protoRoundTrip(t, options).GetReferenceSnapshotVersion() != "ref-snap-1" {
		t.Fatal("GetRankingOptionsV2Response.reference_snapshot_version 往返丢失")
	}
	if got := protoRoundTrip(t, options); len(got.GetTerms()) != 0 || len(got.GetAvailableAcademicYears()) != 1 ||
		got.GetAvailableAcademicYears()[0] != "2025-2026" {
		t.Fatal("仅有学年的修读不应生成虚构学期或丢失学年")
	}
	if protoRoundTrip(t, compute).GetConfirmedReferenceSnapshotVersion() != "ref-snap-1" {
		t.Fatal("ComputeRankingV2Request.confirmed_reference_snapshot_version 往返丢失")
	}

	for _, tc := range []struct {
		name          string
		current       proto.Message
		legacyMax     protoreflect.FieldNumber
		fillLegacy    func(protoreflect.Message)
		legacyChecks  func(*testing.T, protoreflect.Message)
		currentChecks func(*testing.T, proto.Message)
	}{
		{
			name:      "versions",
			current:   versions,
			legacyMax: 4,
			fillLegacy: func(legacy protoreflect.Message) {
				legacy.Set(legacy.Descriptor().Fields().ByNumber(2), protoreflect.ValueOfString("bundle-1"))
				legacy.Set(legacy.Descriptor().Fields().ByNumber(4), protoreflect.ValueOfString("batch-1"))
			},
			legacyChecks: func(t *testing.T, legacy protoreflect.Message) {
				t.Helper()
				if got := legacy.Get(legacy.Descriptor().Fields().ByNumber(2)).String(); got != "bundle-1" {
					t.Fatalf("旧版 RankingVersionsV2.bundle_version 丢失: got=%q", got)
				}
				if got := legacy.Get(legacy.Descriptor().Fields().ByNumber(4)).String(); got != "batch-1" {
					t.Fatalf("旧版 RankingVersionsV2.school_statistics_batch_id 丢失: got=%q", got)
				}
			},
			currentChecks: func(t *testing.T, restored proto.Message) {
				t.Helper()
				got := restored.(*pb.RankingVersionsV2)
				if got.GetBundleVersion() != "bundle-1" || got.GetSchoolStatisticsBatchId() != "batch-1" {
					t.Fatalf("旧二进制反序列化后 RankingVersionsV2 旧字段丢失: %+v", got)
				}
				if got.GetReferenceSnapshotVersion() != "" {
					t.Fatalf("旧二进制不应带出 reference_snapshot_version: got=%q", got.GetReferenceSnapshotVersion())
				}
			},
		},
		{
			name:      "options",
			current:   options,
			legacyMax: 14,
			fillLegacy: func(legacy protoreflect.Message) {
				legacy.Set(legacy.Descriptor().Fields().ByNumber(9), protoreflect.ValueOfString("courses-1"))
				legacy.Set(legacy.Descriptor().Fields().ByNumber(14), protoreflect.ValueOfString("batch-1"))
			},
			legacyChecks: func(t *testing.T, legacy protoreflect.Message) {
				t.Helper()
				if got := legacy.Get(legacy.Descriptor().Fields().ByNumber(9)).String(); got != "courses-1" {
					t.Fatalf("旧版 GetRankingOptionsV2Response.visible_courses_version 丢失: got=%q", got)
				}
				if got := legacy.Get(legacy.Descriptor().Fields().ByNumber(14)).String(); got != "batch-1" {
					t.Fatalf("旧版 GetRankingOptionsV2Response.school_statistics_batch_id 丢失: got=%q", got)
				}
			},
			currentChecks: func(t *testing.T, restored proto.Message) {
				t.Helper()
				got := restored.(*pb.GetRankingOptionsV2Response)
				if len(got.GetOwnAcademicYears()) != 0 || got.GetPopulation().GetSelectionStatus() != "" {
					t.Fatal("不能替旧服务推断本人学年或选择生效状态")
				}
				if got.GetVisibleCoursesVersion() != "courses-1" || got.GetSchoolStatisticsBatchId() != "batch-1" {
					t.Fatalf("旧二进制反序列化后 GetRankingOptionsV2Response 旧字段丢失: %+v", got)
				}
				if got.GetReferenceSnapshotVersion() != "" {
					t.Fatalf("旧二进制不应带出 reference_snapshot_version: got=%q", got.GetReferenceSnapshotVersion())
				}
			},
		},
		{
			name:      "compute",
			current:   compute,
			legacyMax: 7,
			fillLegacy: func(legacy protoreflect.Message) {
				legacy.Set(legacy.Descriptor().Fields().ByNumber(5), protoreflect.ValueOfString("courses-1"))
				legacy.Set(legacy.Descriptor().Fields().ByNumber(6), protoreflect.ValueOfString("bundle-1"))
				legacy.Set(legacy.Descriptor().Fields().ByNumber(7), protoreflect.ValueOfString("op-1"))
			},
			legacyChecks: func(t *testing.T, legacy protoreflect.Message) {
				t.Helper()
				if got := legacy.Get(legacy.Descriptor().Fields().ByNumber(5)).String(); got != "courses-1" {
					t.Fatalf("旧版 ComputeRankingV2Request.confirmed_courses_version 丢失: got=%q", got)
				}
				if got := legacy.Get(legacy.Descriptor().Fields().ByNumber(7)).String(); got != "op-1" {
					t.Fatalf("旧版 ComputeRankingV2Request.operation_id 丢失: got=%q", got)
				}
			},
			currentChecks: func(t *testing.T, restored proto.Message) {
				t.Helper()
				got := restored.(*pb.ComputeRankingV2Request)
				if got.GetConfirmedCoursesVersion() != "courses-1" || got.GetOperationId() != "op-1" {
					t.Fatalf("旧二进制反序列化后 ComputeRankingV2Request 旧字段丢失: %+v", got)
				}
				if got.GetConfirmedReferenceSnapshotVersion() != "" {
					t.Fatalf("旧二进制不应带出 confirmed_reference_snapshot_version: got=%q", got.GetConfirmedReferenceSnapshotVersion())
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			legacyDesc := truncateMessageFields(t, tc.current, tc.legacyMax)

			legacyOnly := dynamicpb.NewMessage(legacyDesc)
			tc.fillLegacy(legacyOnly)
			oldWire, err := proto.Marshal(legacyOnly)
			if err != nil {
				t.Fatal(err)
			}
			fromOld := tc.current.ProtoReflect().New().Interface()
			if err = proto.Unmarshal(oldWire, fromOld); err != nil {
				t.Fatal(err)
			}
			tc.currentChecks(t, fromOld)

			newWire, err := proto.Marshal(tc.current)
			if err != nil {
				t.Fatal(err)
			}
			legacy := dynamicpb.NewMessage(legacyDesc)
			if err = proto.Unmarshal(newWire, legacy); err != nil {
				t.Fatal(err)
			}
			tc.legacyChecks(t, legacy)

			discarded := dynamicpb.NewMessage(legacyDesc)
			if err = (proto.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(newWire, discarded); err != nil {
				t.Fatal(err)
			}
			tc.legacyChecks(t, discarded)

			relayed, err := proto.Marshal(legacy)
			if err != nil {
				t.Fatal(err)
			}
			restored := tc.current.ProtoReflect().New().Interface()
			if err = proto.Unmarshal(relayed, restored); err != nil {
				t.Fatal(err)
			}
			if !proto.Equal(tc.current, restored) {
				t.Fatalf("新版二进制经旧客户端转发后丢失: got=%v want=%v", restored, tc.current)
			}
		})
	}
}

// TestCourseGroupPolicyAC12BoundaryRoundTrip 验证 AC-12 学分截断边界 partial/whole 的契约往返样例。
func TestCourseGroupPolicyAC12BoundaryRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		boundary string
	}{
		{boundary: "partial"},
		{boundary: "whole"},
	} {
		t.Run(tc.boundary, func(t *testing.T) {
			original := &pb.CourseGroupPolicy{
				GroupId:     "elective",
				Enabled:     true,
				Selection:   "all",
				CreditLimit: rankingStringPtr("3"),
				Boundary:    tc.boundary,
				MaxCourses:  rankingUint32Ptr(3),
				MinCourses:  rankingUint32Ptr(1),
				Weight:      "1",
			}
			restored := protoRoundTrip(t, original)
			if restored.GetBoundary() != tc.boundary {
				t.Fatalf("boundary 往返丢失: got=%q want=%q", restored.GetBoundary(), tc.boundary)
			}
			if restored.CreditLimit == nil || restored.GetCreditLimit() != "3" {
				t.Fatal("AC-12 样例 credit_limit=3 往返丢失")
			}
			if restored.GetSelection() != "all" {
				t.Fatalf("selection 往返丢失: got=%q", restored.GetSelection())
			}

			jsonWire, err := protojson.Marshal(original)
			if err != nil {
				t.Fatal(err)
			}
			var fromJSON pb.CourseGroupPolicy
			if err = protojson.Unmarshal(jsonWire, &fromJSON); err != nil {
				t.Fatal(err)
			}
			if !proto.Equal(original, &fromJSON) {
				t.Fatalf("protojson 往返后 CourseGroupPolicy 不一致: got=%v want=%v", &fromJSON, original)
			}
		})
	}

	// 共享验收样例：上限 3、课程顺序 2/2/1 学分。partial 计入 2+1=3，whole 计入 2+2=4；
	// 触发停止的课程均计入 1 门，counted_credit 同时作为加权平均与 counted_credit_bonus 依据。
	partialCourses := []*pb.CourseExplanationV2{
		{CourseKey: "c1", OriginalCredit: "2", CountedCredit: "2", Included: true, BonusEligible: true},
		{CourseKey: "c2", OriginalCredit: "2", CountedCredit: "1", Included: true, BonusEligible: true},
		{CourseKey: "c3", OriginalCredit: "1", CountedCredit: "0", Included: false, Reason: "credit_limit"},
	}
	wholeCourses := []*pb.CourseExplanationV2{
		{CourseKey: "c1", OriginalCredit: "2", CountedCredit: "2", Included: true, BonusEligible: true},
		{CourseKey: "c2", OriginalCredit: "2", CountedCredit: "2", Included: true, BonusEligible: true},
		{CourseKey: "c3", OriginalCredit: "1", CountedCredit: "0", Included: false, Reason: "credit_limit"},
	}
	assertCountedCredits := func(t *testing.T, courses []*pb.CourseExplanationV2, want []string) {
		t.Helper()
		wire, err := proto.Marshal(&pb.ComputeRankingV2Response{Courses: courses})
		if err != nil {
			t.Fatal(err)
		}
		var restored pb.ComputeRankingV2Response
		if err = proto.Unmarshal(wire, &restored); err != nil {
			t.Fatal(err)
		}
		if len(restored.GetCourses()) != 3 {
			t.Fatalf("AC-12 课程解释数量变化: got=%d", len(restored.GetCourses()))
		}
		included := 0
		for i, course := range restored.GetCourses() {
			if course.GetCountedCredit() != want[i] {
				t.Fatalf("第 %d 门 counted_credit 往返丢失: got=%q want=%q", i+1, course.GetCountedCredit(), want[i])
			}
			if course.GetIncluded() {
				included++
			}
		}
		if included != 2 {
			t.Fatalf("触发停止的课程应计入课程数: included=%d want=2", included)
		}
	}
	assertCountedCredits(t, partialCourses, []string{"2", "1", "0"})
	assertCountedCredits(t, wholeCourses, []string{"2", "2", "0"})
}

// referenceDependencyKind 描述最终规则的动态跨学生参照依赖类型。
type referenceDependencyKind string

const (
	depGroupOnly  referenceDependencyKind = "group_only"
	depSchoolOnly referenceDependencyKind = "school_only"
	depMixed      referenceDependencyKind = "mixed"
	depNone       referenceDependencyKind = "none"
)

const (
	schoolSnapshotVersion = "school-snap-1"
	groupSnapshotVersion  = "group-view-1"
	mixedSnapshotVersion  = "mixed-snap-1"
	staleSnapshotVersion  = "stale-snap"
)

func rankingProtoSource(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位契约测试文件")
	}
	path := filepath.Join(filepath.Dir(thisFile), "..", "proto", "academic", "ranking", "v1", "ranking.proto")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func protoCommentBlock(t *testing.T, source, marker string) string {
	t.Helper()
	idx := strings.Index(source, marker)
	if idx < 0 {
		t.Fatalf("源契约缺少标记 %q", marker)
	}
	start := strings.LastIndex(source[:idx], "\n")
	if start < 0 {
		start = 0
	} else {
		start++
	}
	end := strings.Index(source[idx:], "\n")
	if end < 0 {
		return source[start:]
	}
	// 向上收集紧邻的注释行，覆盖多行契约说明。
	blockStart := start
	for blockStart > 0 {
		prevEnd := blockStart - 1
		prevStart := strings.LastIndex(source[:prevEnd], "\n")
		if prevStart < 0 {
			prevStart = 0
		} else {
			prevStart++
		}
		line := strings.TrimSpace(source[prevStart:prevEnd])
		if !strings.HasPrefix(line, "//") {
			break
		}
		blockStart = prevStart
	}
	return source[blockStart : idx+end]
}

func assertCommentContains(t *testing.T, comment, want string) {
	t.Helper()
	if !strings.Contains(comment, want) {
		t.Fatalf("契约注释缺少 %q: %q", want, comment)
	}
}

// optionsSchoolSnapshotVersion 按政策是否开放全校参照范围，给出 Options 应携带的外部数据源版本。
// 难度修正开关本身不构成全校数据源授权；仅允许同组参照时即使开启难度修正也省略全校版本。
func optionsSchoolSnapshotVersion(policy *pb.RankingPolicyV2, availableSchoolVersion string) string {
	if policy == nil {
		return ""
	}
	for _, scope := range policy.GetAllowedReferenceScopes() {
		if strings.HasPrefix(scope, "school_") {
			return availableSchoolVersion
		}
	}
	return ""
}

// previewSnapshotVersion 按最终规则完整可达依赖给出 Preview 应返回的参照快照版本。
func previewSnapshotVersion(kind referenceDependencyKind) string {
	switch kind {
	case depGroupOnly:
		return groupSnapshotVersion
	case depSchoolOnly:
		return schoolSnapshotVersion
	case depMixed:
		return mixedSnapshotVersion
	default:
		return ""
	}
}

// confirmationRequiresPreview 表示正式计算必须回传最终规则 Preview 版本。
func confirmationRequiresPreview(kind referenceDependencyKind) bool {
	return kind == depGroupOnly || kind == depMixed
}

// snapshotConfirmConflict 固化缺失或过期确认值在扣次前冲突的契约语义。
func snapshotConfirmConflict(kind referenceDependencyKind, confirmed, current string) bool {
	if kind == depNone {
		return false
	}
	return confirmed == "" || confirmed != current
}

func rulesForDependency(kind referenceDependencyKind) *pb.RankingRuleSetV2 {
	rules := &pb.RankingRuleSetV2{
		SchemaVersion:  2,
		Period:         &pb.PeriodSelection{Mode: "terms", TermCodes: []string{"2026-2027-1"}},
		Attempts:       &pb.AttemptRulesV2{Preset: "current"},
		BaseAggregator: "credit_weighted",
	}
	switch kind {
	case depGroupOnly:
		rules.ScoreMappings = []*pb.ScoreMappingRule{{
			RuleId:    "group-avg",
			RawTextIn: []string{"免修"},
			Resolve: &pb.ScoreValueResolver{
				Kind: "reference",
				Reference: &pb.ReferenceSpec{
					Scope: "group_course",
					Stat:  "avg",
					Fallback: &pb.ScoreValueResolver{
						Kind:       "fixed",
						FixedValue: rankingStringPtr("60"),
					},
				},
			},
		}}
	case depSchoolOnly:
		rules.Difficulty = &pb.DifficultyModifierConfig{
			Enabled: true,
			Base:    "100",
			AverageSource: &pb.ReferenceSpec{
				Scope: "school_course",
				Stat:  "avg",
			},
		}
	case depMixed:
		rules.ScoreMappings = []*pb.ScoreMappingRule{{
			RuleId:    "group-then-school",
			RawTextIn: []string{"免修"},
			Resolve: &pb.ScoreValueResolver{
				Kind: "reference",
				Reference: &pb.ReferenceSpec{
					Scope: "group_course",
					Stat:  "avg",
					Fallback: &pb.ScoreValueResolver{
						Kind: "reference",
						Reference: &pb.ReferenceSpec{
							Scope: "school_course",
							Stat:  "avg",
						},
					},
				},
			},
		}}
		rules.Difficulty = &pb.DifficultyModifierConfig{
			Enabled: true,
			Base:    "100",
			AverageSource: &pb.ReferenceSpec{
				Scope: "school_course_term",
				Stat:  "avg",
			},
		}
	}
	return rules
}

func previewResponse(includeOwnTrace bool, snapshotVersion string) *pb.PreviewRuleMatchesResponse {
	resp := &pb.PreviewRuleMatchesResponse{
		Valid:             true,
		CanonicalRuleHash: "rule-hash",
		Versions: &pb.RankingVersionsV2{
			BundleVersion:            "bundle-1",
			CanonicalRuleHash:        "rule-hash",
			SchoolStatisticsBatchId:  "batch-1",
			ReferenceSnapshotVersion: snapshotVersion,
		},
		Matches: []*pb.PreviewCourseMatch{{CourseKey: "course-1", CourseCode: "001"}},
	}
	if includeOwnTrace {
		resp.OwnBaseScore = "86.5"
		resp.OwnTotalScore = "87.0"
		resp.OwnCourses = []*pb.CourseExplanationV2{{CourseKey: "course-1", Included: true}}
	}
	return resp
}

// TestReferenceSnapshotConfirmationCallSequences 固化 Options / Preview / Compute 在四种参照依赖下的确认约定。
func TestReferenceSnapshotConfirmationCallSequences(t *testing.T) {
	source := rankingProtoSource(t)
	versionsComment := protoCommentBlock(t, source, "string reference_snapshot_version = 5;")
	assertCommentContains(t, versionsComment, "绑定最终规则全部可达动态参照依赖")
	assertCommentContains(t, versionsComment, "可达回退链")
	assertCommentContains(t, versionsComment, "纯同组动态依赖绑定同组固定参照视图")
	assertCommentContains(t, versionsComment, "纯全校动态依赖绑定全校统计快照")
	assertCommentContains(t, versionsComment, "混合依赖共同绑定两者")
	assertCommentContains(t, versionsComment, "无动态跨学生依赖时为空串")

	optionsComment := protoCommentBlock(t, source, "string reference_snapshot_version = 15;")
	assertCommentContains(t, optionsComment, "严格限定为当前政策所开放外部参照数据源")
	assertCommentContains(t, optionsComment, "全校统计")
	assertCommentContains(t, optionsComment, "仅当政策开放任一 school_* 参照范围时返回")
	assertCommentContains(t, optionsComment, "即使允许难度修正也必须为空串")
	assertCommentContains(t, optionsComment, "难度开关本身不构成全校数据源授权")
	assertCommentContains(t, optionsComment, "当政策未开放任何全校参照时为空串")
	assertCommentContains(t, optionsComment, "纯全校动态依赖且未引入同组参照")
	assertCommentContains(t, optionsComment, "PreviewRuleMatches")

	previewComment := protoCommentBlock(t, source, "message PreviewRuleMatchesResponse {")
	assertCommentContains(t, previewComment, "include_own_trace")
	assertCommentContains(t, previewComment, "versions.reference_snapshot_version")
	assertCommentContains(t, previewComment, "两种取值完全一致")
	previewVersionsComment := protoCommentBlock(t, source, "RankingVersionsV2 versions = 5;")
	assertCommentContains(t, previewVersionsComment, "include_own_trace")
	assertCommentContains(t, previewVersionsComment, "完整可达依赖")
	assertCommentContains(t, previewVersionsComment, "供正式计算回传确认")

	computeComment := protoCommentBlock(t, source, "string confirmed_reference_snapshot_version = 8;")
	assertCommentContains(t, computeComment, "纯同组动态依赖")
	assertCommentContains(t, computeComment, "纯全校动态依赖")
	assertCommentContains(t, computeComment, "同组与全校混合依赖")
	assertCommentContains(t, computeComment, "无动态跨学生依赖")
	assertCommentContains(t, computeComment, "缺失或过期时服务端须在扣次前返回冲突")
	assertCommentContains(t, computeComment, "同组数据或全校批次任一变化")
	assertCommentContains(t, computeComment, "不受全校统计批次轮转或同组变化影响")

	openPolicy := &pb.RankingPolicyV2{
		AllowedReferenceScopes:  []string{"own_courses", "group_course", "school_course"},
		AllowDifficultyModifier: true,
		BundleVersion:           "bundle-1",
	}
	closedPolicy := &pb.RankingPolicyV2{
		AllowedReferenceScopes:  []string{"own_courses", "group_course"},
		AllowDifficultyModifier: false,
		BundleVersion:           "bundle-1",
	}
	groupDifficultyPolicy := &pb.RankingPolicyV2{
		AllowedReferenceScopes:  []string{"own_courses", "group_course"},
		AllowDifficultyModifier: true,
		BundleVersion:           "bundle-1",
	}

	openOptionsVersion := optionsSchoolSnapshotVersion(openPolicy, schoolSnapshotVersion)
	if openOptionsVersion != schoolSnapshotVersion {
		t.Fatalf("开放全校参照时 Options 应携带全校快照版本: got=%q", openOptionsVersion)
	}
	closedOptionsVersion := optionsSchoolSnapshotVersion(closedPolicy, schoolSnapshotVersion)
	if closedOptionsVersion != "" {
		t.Fatalf("未开放全校参照时 Options 版本应为空: got=%q", closedOptionsVersion)
	}
	groupDifficultyOptionsVersion := optionsSchoolSnapshotVersion(groupDifficultyPolicy, schoolSnapshotVersion)
	if groupDifficultyOptionsVersion != "" {
		t.Fatalf("仅允许同组参照时即使开启难度修正也不得返回全校版本: got=%q", groupDifficultyOptionsVersion)
	}

	openOptions := protoRoundTrip(t, &pb.GetRankingOptionsV2Response{
		AllowedReferenceScopes:   openPolicy.GetAllowedReferenceScopes(),
		DifficultyAvailable:      true,
		SchoolStatisticsBatchId:  "batch-1",
		ReferenceSnapshotVersion: openOptionsVersion,
		Versions: &pb.RankingVersionsV2{
			BundleVersion:            "bundle-1",
			SchoolStatisticsBatchId:  "batch-1",
			ReferenceSnapshotVersion: openOptionsVersion,
		},
	})
	if openOptions.GetReferenceSnapshotVersion() != schoolSnapshotVersion {
		t.Fatal("Options 只能携带已开放外部数据源的全校快照版本")
	}
	if openOptions.GetReferenceSnapshotVersion() == groupSnapshotVersion || openOptions.GetReferenceSnapshotVersion() == mixedSnapshotVersion {
		t.Fatal("Options 不得携带同组或混合依赖的最终规则快照版本")
	}

	closedOptions := protoRoundTrip(t, &pb.GetRankingOptionsV2Response{
		AllowedReferenceScopes:   closedPolicy.GetAllowedReferenceScopes(),
		DifficultyAvailable:      false,
		ReferenceSnapshotVersion: closedOptionsVersion,
	})
	if closedOptions.GetReferenceSnapshotVersion() != "" {
		t.Fatalf("政策未开放外部全校数据源时 Options 版本应为空: got=%q", closedOptions.GetReferenceSnapshotVersion())
	}

	groupDifficultyOptions := protoRoundTrip(t, &pb.GetRankingOptionsV2Response{
		AllowedReferenceScopes:   groupDifficultyPolicy.GetAllowedReferenceScopes(),
		DifficultyAvailable:      true,
		ReferenceSnapshotVersion: groupDifficultyOptionsVersion,
	})
	if groupDifficultyOptions.GetReferenceSnapshotVersion() != "" {
		t.Fatalf("仅同组参照且开启难度修正时 Options 仍应省略全校版本: got=%q", groupDifficultyOptions.GetReferenceSnapshotVersion())
	}
	if !groupDifficultyOptions.GetDifficultyAvailable() {
		t.Fatal("仅同组参照时难度修正仍可标记为可用")
	}

	for _, tc := range []struct {
		name              string
		kind              referenceDependencyKind
		mustUsePreview    bool
		optionsMayConfirm bool
	}{
		{name: "纯同组动态依赖", kind: depGroupOnly, mustUsePreview: true},
		{name: "纯全校动态依赖", kind: depSchoolOnly, optionsMayConfirm: true},
		{name: "同组与全校混合依赖", kind: depMixed, mustUsePreview: true},
		{name: "无动态跨学生依赖", kind: depNone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rules := protoRoundTrip(t, rulesForDependency(tc.kind))
			wantPreview := previewSnapshotVersion(tc.kind)

			previewWithoutTrace := protoRoundTrip(t, previewResponse(false, wantPreview))
			previewWithTrace := protoRoundTrip(t, previewResponse(true, wantPreview))
			if previewWithoutTrace.GetVersions().GetReferenceSnapshotVersion() != wantPreview {
				t.Fatalf("include_own_trace=false 预览快照版本错误: got=%q want=%q", previewWithoutTrace.GetVersions().GetReferenceSnapshotVersion(), wantPreview)
			}
			if previewWithTrace.GetVersions().GetReferenceSnapshotVersion() != previewWithoutTrace.GetVersions().GetReferenceSnapshotVersion() {
				t.Fatalf("include_own_trace 真假预览必须返回同一参照快照版本: false=%q true=%q",
					previewWithoutTrace.GetVersions().GetReferenceSnapshotVersion(),
					previewWithTrace.GetVersions().GetReferenceSnapshotVersion())
			}
			if previewWithoutTrace.GetOwnTotalScore() != "" || len(previewWithoutTrace.GetOwnCourses()) != 0 {
				t.Fatal("include_own_trace=false 仍须能返回参照快照版本，且不含本人试算明细")
			}
			if previewWithTrace.GetOwnTotalScore() == "" {
				t.Fatal("include_own_trace=true 应返回本人试算明细")
			}

			if tc.kind == depSchoolOnly && openOptions.GetReferenceSnapshotVersion() != wantPreview {
				t.Fatal("纯全校动态依赖时 Options 与 Preview 的全校快照版本应一致")
			}
			if confirmationRequiresPreview(tc.kind) && openOptions.GetReferenceSnapshotVersion() == wantPreview {
				t.Fatal("同组或混合依赖不得把 Options 全校版本当作最终确认值")
			}
			if tc.kind == depNone && wantPreview != "" {
				t.Fatal("无动态跨学生依赖时 Preview 快照版本应为空")
			}

			var confirmed string
			switch {
			case tc.kind == depNone:
				confirmed = ""
			case tc.optionsMayConfirm:
				confirmed = openOptions.GetReferenceSnapshotVersion()
			default:
				confirmed = previewWithoutTrace.GetVersions().GetReferenceSnapshotVersion()
			}
			compute := protoRoundTrip(t, &pb.ComputeRankingV2Request{
				Rules:                             rules,
				ConfirmedCoursesVersion:           "courses-1",
				ExpectedBundleVersion:             "bundle-1",
				ConfirmedReferenceSnapshotVersion: confirmed,
			})
			if compute.GetConfirmedReferenceSnapshotVersion() != confirmed {
				t.Fatalf("确认版本往返丢失: got=%q want=%q", compute.GetConfirmedReferenceSnapshotVersion(), confirmed)
			}

			if snapshotConfirmConflict(tc.kind, compute.GetConfirmedReferenceSnapshotVersion(), wantPreview) {
				t.Fatal("按契约回传确认值后不应冲突")
			}
			if tc.kind != depNone {
				if !snapshotConfirmConflict(tc.kind, "", wantPreview) {
					t.Fatal("动态依赖缺失确认版本应在扣次前冲突")
				}
				if !snapshotConfirmConflict(tc.kind, staleSnapshotVersion, wantPreview) {
					t.Fatal("动态依赖过期确认版本应在扣次前冲突")
				}
			} else if snapshotConfirmConflict(tc.kind, "", "") {
				t.Fatal("无动态依赖时留空确认值不应冲突")
			}

			if tc.mustUsePreview {
				wrongFromOptions := protoRoundTrip(t, &pb.ComputeRankingV2Request{
					Rules:                             rules,
					ConfirmedReferenceSnapshotVersion: openOptions.GetReferenceSnapshotVersion(),
				})
				if !snapshotConfirmConflict(tc.kind, wrongFromOptions.GetConfirmedReferenceSnapshotVersion(), wantPreview) {
					t.Fatal("同组或混合依赖回传 Options 全校版本应视为未确认最终规则快照")
				}
			}
			if tc.optionsMayConfirm {
				fromPreview := protoRoundTrip(t, &pb.ComputeRankingV2Request{
					Rules:                             rules,
					ConfirmedReferenceSnapshotVersion: previewWithTrace.GetVersions().GetReferenceSnapshotVersion(),
				})
				if snapshotConfirmConflict(tc.kind, fromPreview.GetConfirmedReferenceSnapshotVersion(), wantPreview) {
					t.Fatal("纯全校动态依赖回传 Preview 全校快照版本应可确认")
				}
			}
		})
	}
}

func TestRankingPresetCourseBatchWire(t *testing.T) {
	req := &pb.GetRankingOptionsV2Request{PresetCourseScopes: []*pb.RankingPresetCourseScopeV2{{PresetId: "p", Period: &pb.PeriodSelection{Mode: "terms", TermCodes: []string{"T1"}}, CourseKeys: []string{"A", "B"}}}}
	if got := protoRoundTrip(t, req); !proto.Equal(req, got) {
		t.Fatalf("batch request round trip: %v", got)
	}
	fields := req.ProtoReflect().Descriptor().Fields()
	if f := fields.ByName("preset_course_scopes"); f == nil || f.Number() != 7 {
		t.Fatal("candidate field tag drifted")
	}
	if protoRoundTrip(t, &pb.GetRankingOptionsV2Response{}).GetAvailableCoursePresetIds() != nil {
		t.Fatal("legacy response must not grant any scoped presets")
	}
	out := &pb.GetRankingOptionsV2Response{AvailableCoursePresetIds: []string{"p"}}
	if !proto.Equal(out, protoRoundTrip(t, out)) {
		t.Fatal("allowlist round trip failed")
	}
}

// TestRankingPolicyPublishedDefaultMappingsWire preserves old policy fields,
// and gives absent old peers an empty list rather than implicit authorization.
func TestRankingPolicyPublishedDefaultMappingsWire(t *testing.T) {
	policy := &pb.RankingPolicyV2{}
	assertExactFields(t, policy, map[string]protoreflect.FieldNumber{
		"base": 1, "allowed_reference_scopes": 2, "allow_cross_student_max": 3,
		"allow_difficulty_modifier": 4, "reference_min_participants": 5,
		"bundle_version": 6, "allow_custom_matchers": 7, "published_default_score_mappings": 8,
	})
	msg := policy.ProtoReflect()
	field := msg.Descriptor().Fields().ByName("published_default_score_mappings")
	if field == nil || !field.IsList() || field.Message().Name() != "ScoreMappingRule" {
		t.Fatal("trusted default mappings must be an additive ordered ScoreMappingRule field")
	}
	if protoRoundTrip(t, policy).ProtoReflect().Get(field).List().Len() != 0 {
		t.Fatal("legacy policy cannot grant implicit default mappings")
	}
	fixed := "90"
	list := msg.Mutable(field).List()
	list.Append(protoreflect.ValueOfMessage((&pb.ScoreMappingRule{RuleId: "first", Resolve: &pb.ScoreValueResolver{Kind: "fixed", FixedValue: &fixed}}).ProtoReflect()))
	list.Append(protoreflect.ValueOfMessage((&pb.ScoreMappingRule{RuleId: "second", Resolve: &pb.ScoreValueResolver{Kind: "ignore"}}).ProtoReflect()))
	if !proto.Equal(policy, protoRoundTrip(t, policy)) {
		t.Fatal("published mapping ordering or contents lost on wire")
	}
}
