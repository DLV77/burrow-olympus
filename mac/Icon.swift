import AppKit
let dst=URL(fileURLWithPath:CommandLine.arguments[1])
func draw(_ n:Int, _ name:String) throws {
 let bitmap=NSBitmapImageRep(bitmapDataPlanes:nil,pixelsWide:n,pixelsHigh:n,bitsPerSample:8,samplesPerPixel:4,hasAlpha:true,isPlanar:false,colorSpaceName:.deviceRGB,bytesPerRow:0,bitsPerPixel:0)!
 NSGraphicsContext.saveGraphicsState()
 NSGraphicsContext.current=NSGraphicsContext(bitmapImageRep:bitmap)
 let ctx=NSGraphicsContext.current!.cgContext
 ctx.scaleBy(x:CGFloat(n)/1024,y:CGFloat(n)/1024)
 let bg=NSBezierPath(roundedRect:NSRect(x:84,y:84,width:856,height:856),xRadius:202,yRadius:202)
 let bright=NSColor(srgbRed:0.02,green:0.55,blue:0.49,alpha:1), deep=NSColor(srgbRed:0.015,green:0.14,blue:0.19,alpha:1)
 NSGradient(starting:deep,ending:bright)!.draw(in:bg,angle:58)
 func oval(_ x:CGFloat,_ y:CGFloat,_ w:CGFloat,_ h:CGFloat,_ color:NSColor){
 color.setFill(); NSBezierPath(ovalIn:NSRect(x:x,y:y,width:w,height:h)).fill()
 }
 let sun=NSColor(srgbRed:1,green:0.77,blue:0.33,alpha:1)
 oval(624,633,142,142,sun)
 let ivory=NSColor(srgbRed:0.94,green:1,blue:0.95,alpha:1)
 let ear=NSBezierPath()
 ear.move(to:.init(x:435,y:520))
 ear.curve(to:.init(x:306,y:816),controlPoint1:.init(x:320,y:598),controlPoint2:.init(x:283,y:733))
 ear.curve(to:.init(x:496,y:553),controlPoint1:.init(x:401,y:814),controlPoint2:.init(x:468,y:688))
 ear.curve(to:.init(x:570,y:833),controlPoint1:.init(x:467,y:750),controlPoint2:.init(x:525,y:796))
 ear.curve(to:.init(x:534,y:506),controlPoint1:.init(x:637,y:764),controlPoint2:.init(x:618,y:610))
 ear.close();ivory.setFill();ear.fill()
 oval(296,229,434,354,ivory)
 oval(563,414,42,44,deep)
 oval(690,347,41,35,deep)
 let arc=NSBezierPath();arc.move(to:.init(x:215,y:253));arc.curve(to:.init(x:815,y:271),controlPoint1:.init(x:376,y:180),controlPoint2:.init(x:633,y:245));arc.lineWidth=45;arc.lineCapStyle = .round;sun.setStroke();arc.stroke()
 NSGraphicsContext.restoreGraphicsState()
 try bitmap.representation(using:.png,properties:[:])!.write(to:dst.appendingPathComponent(name))
}
for n in [16,32,128,256,512]{
 try draw(n,"icon_\(n)x\(n).png")
 try draw(n*2,"icon_\(n)x\(n)@2x.png")
}
