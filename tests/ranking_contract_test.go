package tests

import (
	"testing"

	pb "github.com/LDouble/campus-academic-api/pkg/academic/ranking/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/dynamicpb"
)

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
