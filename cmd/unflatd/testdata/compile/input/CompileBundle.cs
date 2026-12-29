using System;
using Foreign.Catalog;

namespace FlatData;

public struct CompileBundle : IFlatbufferObject
{
	public int Id { get; }
	public sbyte SignedScalar { get; }
	public byte UnsignedScalar { get; }
	public sbyte? OptionalSigned { get; }
	public byte? OptionalUnsigned { get; }
	public Nullable<sbyte> NullableSigned { get; }
	public Nullable<byte> NullableUnsigned { get; }
	public SignedFlag Flag { get; }
	public UnsignedMask Mask { get; }
	public RemoteCategory Category { get; }
	public Nullable<Foreign.Catalog.RemoteCategory> OptionalCategory { get; }
	public int SignedStepsLength { get; }
	public int UnsignedBytesLength { get; }
	public int CategoriesLength { get; }

	public sbyte SignedSteps(int j)
	{
		return 0;
	}

	public byte UnsignedBytes(int j)
	{
		return 0;
	}

	public RemoteCategory Categories(int j)
	{
		return RemoteCategory.None;
	}

	public static void AddId(FlatBufferBuilder builder, int id)
	{
	}

	public static void AddSignedScalar(FlatBufferBuilder builder, sbyte signedScalar)
	{
	}

	public static void AddUnsignedScalar(FlatBufferBuilder builder, byte unsignedScalar)
	{
	}

	public static void AddOptionalSigned(FlatBufferBuilder builder, sbyte? optionalSigned)
	{
	}

	public static void AddOptionalUnsigned(FlatBufferBuilder builder, byte? optionalUnsigned)
	{
	}

	public static void AddNullableSigned(FlatBufferBuilder builder, Nullable<sbyte> nullableSigned)
	{
	}

	public static void AddNullableUnsigned(FlatBufferBuilder builder, Nullable<byte> nullableUnsigned)
	{
	}

	public static void AddFlag(FlatBufferBuilder builder, SignedFlag flag)
	{
	}

	public static void AddMask(FlatBufferBuilder builder, UnsignedMask mask)
	{
	}

	public static void AddCategory(FlatBufferBuilder builder, RemoteCategory category)
	{
	}

	public static void AddOptionalCategory(FlatBufferBuilder builder, Nullable<Foreign.Catalog.RemoteCategory> optionalCategory)
	{
	}

	public static void StartSignedStepsVector(FlatBufferBuilder builder, int numElems)
	{
	}

	public static void CreateSignedStepsVector(FlatBufferBuilder builder, sbyte[] data)
	{
	}

	public static void StartUnsignedBytesVector(FlatBufferBuilder builder, int numElems)
	{
	}

	public static void CreateUnsignedBytesVector(FlatBufferBuilder builder, byte[] data)
	{
	}

	public static void StartCategoriesVector(FlatBufferBuilder builder, int numElems)
	{
	}

	public static void CreateCategoriesVector(FlatBufferBuilder builder, RemoteCategory[] data)
	{
	}

	public static void FinishCompileBundleBuffer(FlatBufferBuilder builder, int offset)
	{
	}
}
