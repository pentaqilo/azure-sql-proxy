import java.sql.*;
class Local {
 public static void main(String[] args) throws Exception {
  try(Connection c=DriverManager.getConnection("jdbc:sqlserver://localhost:"+args[0]+";encrypt=true;trustServerCertificate=false;loginTimeout=6","azure","local-test");
      Statement s=c.createStatement();ResultSet r=s.executeQuery("SELECT 1")){
   if(!r.next() || r.getInt(1)!=1) throw new AssertionError();
   System.out.println("Local JDBC SELECT 1 OK");
  }
 }
}
