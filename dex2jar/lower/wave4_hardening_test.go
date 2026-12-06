package lower

import (
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
	"github.com/yaklang/javajive/dex2jar/model"
)

func TestWave4StackMapPlatformAndroid34Throwables(t *testing.T) {
	l := &methodLowerer{hierarchy: map[string]*model.Class{}}
	cases := []struct {
		a, b, want string
	}{
		{"org/json/JSONException", "java/io/IOException", "java/lang/Exception"},
		{"org/xmlpull/v1/XmlPullParserException", "org/xml/sax/SAXException", "java/lang/Exception"},
		{"org/xml/sax/SAXParseException", "org/xml/sax/SAXNotRecognizedException", "org/xml/sax/SAXException"},
		{"javax/xml/parsers/ParserConfigurationException", "java/sql/SQLException", "java/lang/Exception"},
		{"java/sql/BatchUpdateException", "java/sql/SQLTimeoutException", "java/sql/SQLException"},
		{"org/w3c/dom/DOMException", "java/time/DateTimeException", "java/lang/RuntimeException"},
		{"java/time/format/DateTimeParseException", "java/time/zone/ZoneRulesException", "java/time/DateTimeException"},
		{"javax/xml/parsers/FactoryConfigurationError", "java/lang/AssertionError", "java/lang/Error"},
		{"javax/security/auth/login/LoginException", "javax/security/cert/CertificateException", "java/lang/Exception"},
	}
	for _, tc := range cases {
		if got := l.commonVerifyClass(tc.a, tc.b); got != tc.want {
			t.Errorf("LCA(%s, %s) = %q, want %q", tc.a, tc.b, got, tc.want)
		}
		if !l.isProvablyThrowable(tc.a) {
			t.Errorf("isProvablyThrowable(%s) = false, want true", tc.a)
		}
		if !l.isProvablyThrowable(tc.b) {
			t.Errorf("isProvablyThrowable(%s) = false, want true", tc.b)
		}
	}
}

func TestWave4VerifyTypeForZeroSlotAndJoinSlotFramesInto(t *testing.T) {
	wantTags := map[classfilebuilder.LocalKind]classfilebuilder.VerifyTag{
		classfilebuilder.IntLocal:    classfilebuilder.VerifyInt,
		classfilebuilder.FloatLocal:  classfilebuilder.VerifyFloat,
		classfilebuilder.LongLocal:   classfilebuilder.VerifyLong,
		classfilebuilder.DoubleLocal: classfilebuilder.VerifyDouble,
		classfilebuilder.RefLocal:    classfilebuilder.VerifyNull,
	}
	for lk, want := range wantTags {
		if got := verifyTypeForZeroSlot(lk).Tag; got != want {
			t.Fatalf("verifyTypeForZeroSlot(%v).Tag = %v, want %v", lk, got, want)
		}
	}

	l := &methodLowerer{hierarchy: map[string]*model.Class{}}
	dst := slotFrame{
		{vt: classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyNull}},
		{vt: classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyObject, Class: "org/json/JSONException"}, throwable: true},
		{vt: classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyInt}},
		topSlotEntry(),
	}
	src := slotFrame{
		{vt: classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyObject, Class: "java/lang/String"}},
		{vt: classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyObject, Class: "java/io/IOException"}, throwable: true},
		{vt: classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyFloat}},
		{vt: classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyInt}},
	}
	if !l.joinSlotFramesInto(dst, src) {
		t.Fatal("expected joinSlotFramesInto to report changed=true")
	}
	if dst[0].vt.Tag != classfilebuilder.VerifyObject || dst[0].vt.Class != "java/lang/String" {
		t.Fatalf("slot 0 = %+v, want Object(java/lang/String)", dst[0].vt)
	}
	if dst[1].vt.Tag != classfilebuilder.VerifyObject || dst[1].vt.Class != "java/lang/Exception" || !dst[1].throwable {
		t.Fatalf("slot 1 = %+v, want throwable Object(java/lang/Exception)", dst[1])
	}
	if dst[2].vt.Tag != classfilebuilder.VerifyTop {
		t.Fatalf("slot 2 = %+v, want Top", dst[2].vt)
	}
	if dst[3].vt.Tag != classfilebuilder.VerifyTop {
		t.Fatalf("slot 3 = %+v, want Top", dst[3].vt)
	}
	if l.joinSlotFramesInto(dst, dst) {
		t.Fatal("expected idempotent joinSlotFramesInto to report changed=false")
	}
}

func TestWave4UninitTryCatchLocalPreInitVerifies(t *testing.T) {
	// A non-parameter local v0 is defined inside a try block ONLY after a
	// potentially-throwing call, then read after the catch handler joins back
	// to the return block. Before Fix 5, the handler path left v0 as VerifyTop,
	// producing a VerifyError on the post-catch read. Pre-initializing v0 in the
	// prologue makes the lowered bytecode pass strict -Xverify:all.
	const owner = "Ldex/Wave4UninitTry;"
	file := &model.File{
		Entry: "classes.dex",
		Types: []model.Type{
			{Descriptor: owner},
			{Descriptor: "I"},
			{Descriptor: "V"},
			{Descriptor: "Ljava/lang/Exception;"},
			{Descriptor: "[Ljava/lang/String;"},
		},
		Protos: []model.Proto{
			{ReturnType: "I", Parameters: []string{"I"}, ParameterTypes: []uint32{1}},
			{ReturnType: "I", Parameters: nil},
			{ReturnType: "V", Parameters: []string{"[Ljava/lang/String;"}, ParameterTypes: []uint32{4}},
		},
		Methods: []model.MethodID{
			{Class: owner, Name: "probe", ProtoIndex: 0},
			{Class: owner, Name: "helper", ProtoIndex: 1},
			{Class: owner, Name: "main", ProtoIndex: 2},
		},
		Classes: []model.Class{
			{
				Descriptor:  owner,
				AccessFlags: 0x0001,
				Superclass:  "Ljava/lang/Object;",
				DirectMethods: []model.EncodedMethod{
					{
						Method:      model.MethodID{Class: owner, Name: "helper", ProtoIndex: 1},
						AccessFlags: 0x0009,
						Code: &model.Code{
							RegistersSize: 1,
							InsSize:       0,
							OutsSize:      0,
							Instructions: []uint16{
								0x7012, // const/4 v0, 7
								0x000f, // return v0
							},
						},
					},
					{
						Method:      model.MethodID{Class: owner, Name: "probe", ProtoIndex: 0},
						AccessFlags: 0x0009,
						Code: &model.Code{
							RegistersSize: 3, // v0=local(uninit on catch), v1=tmp, v2=param0
							InsSize:       1,
							OutsSize:      0,
							Instructions: []uint16{
								// try [0, 4): invoke-static helper(); move-result v0; goto +4 (pc 8)
								0x0071, 0x0001, 0x0000, // pc 0..2: invoke-static {} helper()I
								0x000a, // pc 3: move-result v0
								0x0428, // pc 4: goto +4 -> pc 8
								// catch handler at pc 5: move-exception v1; if-eqz v2, +2 (pc 8)
								0x010d,         // pc 5: move-exception v1
								0x0238, 0x0002, // pc 6..7: if-eqz v2, +2 -> pc 8 (v0 still uninit!)
								// pc 8: return v0
								0x000f, // pc 8: return v0
							},
							Tries: []model.Try{
								{
									StartAddress:     0,
									InstructionCount: 4,
									Handler: model.CatchHandler{
										Handlers: []model.TypedHandler{
											{TypeIndex: 3, Type: "Ljava/lang/Exception;", Address: 5},
										},
									},
								},
							},
						},
					},
					{
						Method:      model.MethodID{Class: owner, Name: "main", ProtoIndex: 2},
						AccessFlags: 0x0009,
						Code: &model.Code{
							RegistersSize: 2,
							InsSize:       1,
							OutsSize:      1,
							Instructions: []uint16{
								0x1012,                 // const/4 v0, 1
								0x1071, 0x0000, 0x0000, // invoke-static {v0} probe(I)I
								0x000e, // return-void
							},
						},
					},
				},
			},
		},
	}

	raw, err := LowerClass(file, &file.Classes[0])
	if err != nil {
		t.Fatalf("LowerClass failed: %v", err)
	}
	runMultipleWithVerify(t, map[string][]byte{"dex/Wave4UninitTry": raw}, "dex.Wave4UninitTry")

	lowerer := &methodLowerer{}
	if got := lowerer.findUninitReadSlots(nil); got != nil {
		t.Fatalf("findUninitReadSlots(nil) = %v, want nil", got)
	}
}
