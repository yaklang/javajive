package javaclassparser

import "testing"

// A literal brace in one method cannot change the capture types in adjacent methods.
func TestMethodRangeStringBraceIsLoadBearing(t *testing.T) {
	roundTripGenericFlow(t, "CaptureBrace", `import java.lang.reflect.Method;
import java.util.function.Supplier;
public class CaptureBrace {
 static String render() { return new StringBuilder("{").append("value}").toString(); }
 static Supplier<Class<?>> result(Method method) { return () -> method.getReturnType(); }
 static Supplier<Integer> next(Integer value) { return () -> value + 1; }
 public static void main(String[] args) throws Exception {
  Method method = CaptureBrace.class.getDeclaredMethod("render");
  System.out.println(render() + ":" + result(method).get().getName() + ":" + next(8).get());
 }
}`, Precision)
}
