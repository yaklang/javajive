package javaclassparser

import "testing"

func TestAdversarialLambdaCaptureLiftedDeclarationRuntime(t *testing.T) {
	const fixture = `import java.util.function.Supplier;
class LayoutCaptureOwner {
 static int effects;
	static Supplier<Supplier<Object>>[] make(Object[] input) {
  Supplier<Supplier<Object>>[] result = new Supplier[input.length];
  try {
   for (int i=0;i<input.length;i++) {
    final Object snapshot = input[i];
    Supplier<Supplier<Object>> var2 = () -> {
     effects++;
     Supplier<Object> lv1_3 = () -> {
      effects+=100;
      return snapshot;
     };
     return lv1_3;
    };
    result[i]=var2;
   }
  } finally { effects+=10000; }
  return result;
 }
}
class LayoutCaptureDriver {
 public static void main(String[]args) {
  int rows=0;
  for(int seed=-16;seed<=16;seed++) {
   int[] first={seed},second={seed};
   Object[] input={first,null,second,first};
   LayoutCaptureOwner.effects=0;
   Supplier<Supplier<Object>>[] closures=LayoutCaptureOwner.make(input);
   if(LayoutCaptureOwner.effects!=10000)throw new AssertionError("eager body or lost cleanup");
   input[0]=second;input[1]=first;first[0]+=37;
   Object[] expected={first,null,second,first};
   for(int i=0;i<4;i++) {
    Supplier<Object> nested=closures[i].get();
    for(int repeat=0;repeat<3;repeat++) {
     Object actual=nested.get();
     if(actual!=expected[i])throw new AssertionError("factory-time reference identity");
     if(actual!=null&&((int[])actual)[0]!=(i==2?seed:seed+37))throw new AssertionError("live heap contents");
     rows++;
    }
   }
   if(LayoutCaptureOwner.effects!=11204)throw new AssertionError("deferred nested effects");
  }
  System.out.println(rows+":layout:snapshot:identity:null:heap:deferred:finally");
 }
}`
	roundTripGenericFlowUnits(t, "LayoutCaptureDriver", fixture, nil, []string{"LayoutCaptureOwner"}, Precision)
}
