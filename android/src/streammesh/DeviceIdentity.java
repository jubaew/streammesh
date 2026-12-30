package streammesh;

import android.security.keystore.KeyGenParameterSpec;
import android.security.keystore.KeyProperties;
import java.security.*;
import java.security.spec.ECGenParameterSpec;
import java.security.interfaces.ECPublicKey;

public final class DeviceIdentity implements mesh.DeviceSigner {
    private static final String ALIAS="streammesh.install.p256";
    private static String fingerprint;
    private final PrivateKey key;
    private final byte[] point=new byte[65];

    public static synchronized String install() throws Exception {
        if (fingerprint==null) fingerprint=mesh.Mesh.installSigner(new DeviceIdentity());
        return fingerprint;
    }
    private void coordinate(byte[] b,int offset){
        int n=Math.min(32,b.length);
        System.arraycopy(b,b.length-n,point,offset+32-n,n);
    }
    private DeviceIdentity() throws Exception {
        KeyStore store=KeyStore.getInstance("AndroidKeyStore");
        store.load(null);
        if(!store.containsAlias(ALIAS)){
            KeyPairGenerator g=KeyPairGenerator.getInstance(KeyProperties.KEY_ALGORITHM_EC,"AndroidKeyStore");
            g.initialize(new KeyGenParameterSpec.Builder(ALIAS,KeyProperties.PURPOSE_SIGN)
                .setAlgorithmParameterSpec(new ECGenParameterSpec("secp256r1"))
                .setDigests(KeyProperties.DIGEST_SHA256).build());
            g.generateKeyPair();
        }
        key=(PrivateKey)store.getKey(ALIAS,null);
        ECPublicKey pub=(ECPublicKey)store.getCertificate(ALIAS).getPublicKey();
        point[0]=4;
        coordinate(pub.getW().getAffineX().toByteArray(),1);
        coordinate(pub.getW().getAffineY().toByteArray(),33);
    }
    public byte[] publicBytes(){return point.clone();}
    public byte[] signMessage(byte[] data){
        try {
            Signature s=Signature.getInstance("SHA256withECDSA");
            s.initSign(key);s.update(data);return s.sign();
        } catch(GeneralSecurityException e){return null;}
    }
}
